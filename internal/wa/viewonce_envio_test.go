package wa

import (
	"errors"
	"os"
	"strings"
	"testing"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types/events"

	"whats-go/internal/model"
)

// A foto/vídeo de visualização única sai com viewOnce no conteúdo e dentro de
// ViewOnceMessageV2; a whatsmeow a desembrulha como visualização única e a leitura do app
// (convertContent) a reconhece. O temporizador da conversa vai no conteúdo de dentro.
func TestViewOnceMessage(t *testing.T) {
	meta := &mediaMeta{Kind: "image", DirectPath: "/v/t62/x", MediaKey: []byte{1}, FileLength: 10, Mime: "image/jpeg"}
	for _, kind := range []model.MsgType{model.TypeImage, model.TypeVideo} {
		m := &model.Message{Type: kind, Text: "legenda", Width: 640, Height: 480, Duration: 3}
		msg := viewOnceMessage(protoFromMeta(meta, m, nil))
		if msg.GetImageMessage() != nil || msg.GetVideoMessage() != nil || msg.GetViewOnceMessage() != nil {
			t.Fatalf("%s: conteúdo fora do invólucro V2: %v", kind, msg)
		}
		in := msg.GetViewOnceMessageV2().GetMessage()
		if in == nil {
			t.Fatalf("%s: sem ViewOnceMessageV2", kind)
		}
		if kind == model.TypeImage && (!in.GetImageMessage().GetViewOnce() || in.GetImageMessage().GetJPEGThumbnail() != nil) {
			t.Errorf("imagem: viewOnce=%v miniatura=%d", in.GetImageMessage().GetViewOnce(), len(in.GetImageMessage().GetJPEGThumbnail()))
		}
		if kind == model.TypeVideo && (!in.GetVideoMessage().GetViewOnce() || in.GetVideoMessage().GetGifPlayback()) {
			t.Errorf("vídeo: viewOnce=%v gif=%v", in.GetVideoMessage().GetViewOnce(), in.GetVideoMessage().GetGifPlayback())
		}
		// como a whatsmeow e o app leem a mensagem (a nossa cópia e a do destinatário)
		evt := (&events.Message{RawMessage: msg}).UnwrapRaw()
		if !evt.IsViewOnce || !evt.IsViewOnceV2 {
			t.Errorf("%s: whatsmeow não viu visualização única", kind)
		}
		var got model.Message
		if !convertContent(evt.Message, &got, tRes) || got.Type != kind || !got.ViewOnce || got.Text != "legenda" {
			t.Errorf("%s: lida como %s viewOnce=%v texto=%q", kind, got.Type, got.ViewOnce, got.Text)
		}
		// mensagens temporárias: o ContextInfo fica no conteúdo de dentro
		applyExpiration(viewOnceInner(msg), 86400, 0)
		if contextOf(msg).GetExpiration() != 86400 {
			t.Errorf("%s: temporizador não chegou ao conteúdo", kind)
		}
	}
	doc := &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{}}
	if viewOnceMessage(doc) != doc || viewOnceMessage(nil) != nil {
		t.Error("documento (ou nil) não deveria ser embrulhado")
	}
	if viewOnceInner(&waE2E.Message{Conversation: new(string)}) != nil {
		t.Error("texto comum tem invólucro?")
	}
}

// Visualização única gravada sem a mídia: nem caminho, nem miniatura, nem dados para
// baixar; o convertido do cache é apagado e o original do usuário fica.
func TestITSendViewOnceOffline(t *testing.T) {
	files := genMedia(t)
	e := newIT(t)
	if err := e.c.SendMedia(tAna.String(), files["pdf"], model.TypeDocument, "", model.SendOpts{ViewOnce: true}); err == nil || errors.Is(err, errNotConnected) {
		t.Errorf("documento de visualização única aceito: %v", err)
	}
	for _, c := range []struct {
		file string
		kind model.MsgType
	}{{files["image"], model.TypeImage}, {files["mkv"], model.TypeVideo}} {
		e.log.reset()
		err := e.c.SendMedia(tAna.String(), c.file, c.kind, "uma vez", model.SendOpts{ViewOnce: true})
		if !errors.Is(err, errNotConnected) {
			t.Fatalf("%s desconectado: %v", c.kind, err)
		}
		ms, _ := e.st.MessagesBefore(tAna.String(), nil, 1)
		if len(ms) != 1 {
			t.Fatal("mensagem não ficou no store")
		}
		m := ms[0]
		if !m.ViewOnce || m.Type != c.kind || m.Text != "uma vez" || m.MediaPath != "" || len(m.Thumb) != 0 || len(m.MediaMeta) != 0 {
			t.Errorf("%s: viewOnce=%v tipo=%s texto=%q caminho=%q miniatura=%d meta=%d", c.kind, m.ViewOnce, m.Type, m.Text, m.MediaPath, len(m.Thumb), len(m.MediaMeta))
		}
		if _, err := os.Stat(c.file); err != nil {
			t.Errorf("original do usuário sumiu: %v", err)
		}
	}
	if left := listFilesIn(e.cache, func(p string) bool { return strings.Contains(p, "/media/") }); len(left) != 0 {
		t.Errorf("convertido de visualização única ficou no cache: %v", left)
	}
}
