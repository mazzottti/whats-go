package wa

import (
	"context"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waHistorySync"
	wastore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// lateContacts entrega o push name logo depois da primeira consulta do contato: quem consultou fica
// com o valor antigo, como quando a whatsmeow despacha events.PushName em paralelo à mensagem.
type lateContacts struct {
	wastore.ContactStore
	c    *Client
	jid  types.JID
	name string
	done bool
}

func (l *lateContacts) GetContact(ctx context.Context, j types.JID) (types.ContactInfo, error) {
	info, err := l.ContactStore.GetContact(ctx, j)
	if j == l.jid && !l.done {
		l.done = true
		if _, _, err := l.PutPushName(ctx, j, l.name); err != nil {
			return info, err
		}
		l.c.handleEvent(&events.PushName{JID: j, NewPushName: l.name})
	}
	return info, err
}

// TestNameArrivesDuringLookup: o nome que chega entre a consulta e a gravação não pode se perder.
func TestNameArrivesDuringLookup(t *testing.T) {
	setup := func(t *testing.T) *itEnv {
		e := newIT(t)
		st := e.c.wa().Store
		st.Contacts = &lateContacts{ContactStore: st.Contacts, c: e.c, jid: itUnknown, name: "Fulano"}
		return e
	}
	t.Run("cache", func(t *testing.T) {
		e := setup(t)
		e.c.DisplayName(itUnknown.String())
		if n := e.c.DisplayName(itUnknown.String()); n != "Fulano" {
			t.Errorf("nome antigo ficou no cache: %q", n)
		}
	})
	t.Run("conversa nova", func(t *testing.T) {
		e := setup(t)
		if ch := e.c.ensureChat(itUnknown.String()); ch == nil || ch.Name != "Fulano" {
			t.Errorf("conversa criada com o nome antigo: %+v", ch)
		}
	})
	t.Run("histórico", func(t *testing.T) {
		e := setup(t)
		e.inject(&events.HistorySync{Data: &waHistorySync.HistorySync{
			SyncType: waHistorySync.HistorySync_RECENT.Enum(),
			Conversations: []*waHistorySync.Conversation{{
				ID: proto.String(itUnknown.String()), Pinned: proto.Uint32(uint32(time.Now().Unix())),
			}},
		}})
		if ch := e.chat(itUnknown); ch == nil || ch.Name != "Fulano" {
			t.Errorf("conversa importada com o nome antigo: %+v", ch)
		}
	})
}
