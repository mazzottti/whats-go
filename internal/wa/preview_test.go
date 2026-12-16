package wa

import (
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/model"
)

// prévia da conversa depois de responder: a mensagem própria vira a última.
func TestOwnReplyBecomesPreview(t *testing.T) {
	now := time.Now()
	own := func(c *Client, id, text string) {
		t.Helper()
		m := &model.Message{ChatJID: tAna.String(), ID: id, FromMe: true, TS: time.Now().Unix(),
			Type: model.TypeText, Text: text, Status: model.StatusPending}
		if err := c.storePending(m); err != nil {
			t.Fatal(err)
		}
	}
	last := func(fs *fakeStore) *model.Chat {
		t.Helper()
		ch, _ := fs.Chat(tAna.String())
		if ch == nil {
			t.Fatal("conversa não existe")
		}
		return ch
	}

	t.Run("mesmo segundo", func(t *testing.T) {
		c, fs, _ := newTestClient(t)
		c.handleEvent(dmAt("IN1", now, "pergunta"))
		own(c, "OUT1", "resposta")
		if ch := last(fs); ch.LastPreview != "resposta" || !ch.LastFromMe {
			t.Fatalf("prévia: %q (minha=%v)", ch.LastPreview, ch.LastFromMe)
		}
	})
	// relógio do computador 2 min atrasado: a recebida tem hora do servidor "no futuro"
	t.Run("relógio atrasado", func(t *testing.T) {
		c, fs, _ := newTestClient(t)
		c.handleEvent(dmAt("IN1", now.Add(2*time.Minute), "pergunta"))
		own(c, "OUT1", "resposta")
		ch := last(fs)
		if ch.LastPreview != "resposta" || !ch.LastFromMe {
			t.Fatalf("relógio atrasado: prévia %q (minha=%v)", ch.LastPreview, ch.LastFromMe)
		}
		m, _ := fs.Message(tAna.String(), "OUT1")
		in, _ := fs.Message(tAna.String(), "IN1")
		if m.TS < in.TS {
			t.Fatalf("resposta ficou antes da pergunta: %d < %d", m.TS, in.TS)
		}
	})
	// last_ts absurdo (histórico com data errada, 1 dia à frente): não arrasta a hora da
	// mensagem própria; a ordem fica pela hora real
	t.Run("last_ts absurdo", func(t *testing.T) {
		c, fs, _ := newTestClient(t)
		c.handleEvent(dmAt("IN1", now.Add(24*time.Hour), "futuro"))
		own(c, "OUT1", "resposta")
		m, _ := fs.Message(tAna.String(), "OUT1")
		if m.TS > now.Unix()+5 {
			t.Fatalf("hora da própria seguiu um last_ts absurdo: %d", m.TS-now.Unix())
		}
	})
	// resposta enviada pelo celular (IsFromMe), citando a mensagem da pessoa
	t.Run("pelo celular", func(t *testing.T) {
		c, fs, _ := newTestClient(t)
		c.handleEvent(dmAt("IN1", now, "pergunta"))
		e := dm(&waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text: proto.String("respondi pelo celular"),
			ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("IN1"),
				Participant: proto.String(tAna.String())},
		}})
		e.Info.MessageSource = types.MessageSource{Chat: tAna, Sender: types.NewADJID(tMe.User, 0, 0), IsFromMe: true}
		e.Info.ID, e.Info.Timestamp = "OUT2", now.Add(time.Second)
		c.handleEvent(e)
		if ch := last(fs); ch.LastPreview != "respondi pelo celular" || !ch.LastFromMe {
			t.Fatalf("pelo celular: prévia %q (minha=%v)", ch.LastPreview, ch.LastFromMe)
		}
	})
}

func TestOwnTS(t *testing.T) {
	ch := &model.Chat{LastTS: 1000}
	for _, tc := range []struct{ now, want int64 }{
		{1000, 1000}, {1200, 1200}, {990, 1000}, {1000 - maxClockLag, 1000}, {1000 - maxClockLag - 1, 1000 - maxClockLag - 1},
	} {
		if got := ownTS(tc.now, ch); got != tc.want {
			t.Fatalf("ownTS(%d) = %d, esperado %d", tc.now, got, tc.want)
		}
	}
	if ownTS(5, nil) != 5 {
		t.Fatal("sem conversa")
	}
}
