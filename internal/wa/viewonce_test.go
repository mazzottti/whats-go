package wa

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/model"
)

func voImage(id string, ts time.Time) *events.Message {
	return live(tAna, tAna, id, ts, &waE2E.Message{ViewOnceMessageV2: &waE2E.FutureProofMessage{Message: &waE2E.Message{
		ImageMessage: &waE2E.ImageMessage{Mimetype: proto.String("image/jpeg"), ViewOnce: proto.Bool(true),
			Caption: proto.String("segredo"), MediaKey: []byte{1}, DirectPath: proto.String("/v/vo"),
			JPEGThumbnail: []byte{0xff, 0xd8}}}}})
}

// Recebida: sem miniatura, prévia sem legenda; abrir marca como aberta e esquece a mídia;
// abrir de novo não baixa.
func TestViewOnceOpened(t *testing.T) {
	e := newIT(t)
	e.inject(voImage("VO1", time.Unix(1_700_000_000, 0)))
	m := e.msg(tAna, "VO1")
	if m == nil || !m.ViewOnce || m.Thumb != nil || len(m.MediaMeta) == 0 || m.ViewOnceOpened() {
		t.Fatalf("recebida: %+v", m)
	}
	if p := e.chat(tAna).LastPreview; p != "Foto de visualização única" {
		t.Fatalf("prévia: %q", p)
	}
	file := filepath.Join(t.TempDir(), "vo.jpg")
	must(t, os.WriteFile(file, []byte("x"), 0o644))
	must(t, e.st.SetMediaPath(tAna.String(), "VO1", file))

	must(t, e.c.MarkViewOnceOpened(context.Background(), tAna.String(), "VO1")) // desconectado: sem recibo, sem erro
	m = e.msg(tAna, "VO1")
	if !m.ViewOnceOpened() || m.MediaMeta != nil || m.MediaPath != "" || m.Thumb != nil {
		t.Fatalf("aberta: %+v", m)
	}
	if countEv[model.EvMessageChanged](e.log, func(v model.EvMessageChanged) bool { return v.ID == "VO1" }) == 0 {
		t.Fatal("sem EvMessageChanged")
	}
	if _, err := e.c.DownloadMedia(context.Background(), tAna.String(), "VO1"); err == nil {
		t.Fatal("baixou de novo a visualização única aberta")
	}
	// a própria função não apaga o arquivo (o visualizador apaga ao fechar)
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("arquivo: %v", err)
	}
}

// Aberta no celular (recibo "played" vindo de mim): marca aqui também e apaga o arquivo,
// salvo com a chave de rever ligada.
func TestViewOnceOpenedOnPhone(t *testing.T) {
	e := newIT(t)
	e.inject(voImage("VO2", time.Unix(1_700_000_000, 0)), voImage("VO3", time.Unix(1_700_000_010, 0)))
	file := filepath.Join(t.TempDir(), "vo.jpg")
	must(t, os.WriteFile(file, []byte("x"), 0o644))
	must(t, e.st.SetMediaPath(tAna.String(), "VO2", file))
	mine := types.MessageSource{Chat: tAna, Sender: tMe, IsFromMe: true}

	must(t, e.st.SetSetting(model.SetViewOnceKeep, "1"))
	e.c.handleEvent(&events.Receipt{MessageSource: mine, MessageIDs: []string{"VO2"}, Type: types.ReceiptTypePlayed})
	if e.msg(tAna, "VO2").ViewOnceOpened() {
		t.Fatal("com a chave de rever, o recibo do celular não deveria fechar a mensagem")
	}
	must(t, e.st.SetSetting(model.SetViewOnceKeep, "0"))
	e.c.handleEvent(&events.Receipt{MessageSource: mine, MessageIDs: []string{"VO2"}, Type: types.ReceiptTypePlayed})
	e.c.handleEvent(&events.Receipt{MessageSource: mine, MessageIDs: []string{"VO3"}, Type: types.ReceiptTypePlayedSelf})
	if m := e.msg(tAna, "VO2"); !m.ViewOnceOpened() || m.MediaPath != "" {
		t.Fatalf("VO2: %+v", m)
	}
	if !e.msg(tAna, "VO3").ViewOnceOpened() {
		t.Fatal("VO3 (played-self) não marcada")
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("arquivo não apagado: %v", err)
	}
}

func TestViewOnceQuotePreview(t *testing.T) {
	q := &waE2E.Message{ViewOnceMessageV2: &waE2E.FutureProofMessage{Message: &waE2E.Message{
		VideoMessage: &waE2E.VideoMessage{Caption: proto.String("segredo")}}}}
	if p := previewOf(q); p != "Vídeo de visualização única" {
		t.Fatalf("citação: %q", p)
	}
	if p := previewOf(&waE2E.Message{ImageMessage: &waE2E.ImageMessage{ViewOnce: proto.Bool(true)}}); p != "Foto de visualização única" {
		t.Fatalf("citação (campo viewOnce): %q", p)
	}
}
