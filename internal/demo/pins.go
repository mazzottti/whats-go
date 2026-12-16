package demo

import (
	"errors"
	"slices"
	"time"

	"whats-go/internal/model"
)

// Mensagens fixadas e temporárias guardadas (model.Pins), gravadas no store de verdade. As
// ações aparecem na hora e voltam ao estado anterior se o "envio" falhar (FailNext com
// "pinmsg" ou "keep").

var _ model.Pins = (*Backend)(nil)

const setDemoPins = "demo_pins_seeded"

func (b *Backend) pinStore() model.PinStore {
	ps, _ := b.st.(model.PinStore)
	return ps
}

func (b *Backend) PinnedMessages(chatJID string) ([]model.Pin, error) {
	if ps := b.pinStore(); ps != nil {
		return ps.Pins(chatJID, time.Now().Unix())
	}
	return nil, nil
}

func (b *Backend) KeepOf(chatJID, msgID string) (*model.Keep, error) {
	if ps := b.pinStore(); ps != nil {
		return ps.KeepOf(chatJID, msgID)
	}
	return nil, nil
}

func (b *Backend) KeptIDs(chatJID string) ([]string, error) {
	if ps := b.pinStore(); ps != nil {
		return ps.KeptIDs(chatJID)
	}
	return nil, nil
}

func (b *Backend) target(chatJID, msgID string) (*model.Message, model.PinStore, error) {
	ps := b.pinStore()
	if ps == nil {
		return nil, nil, errors.New("recurso indisponível")
	}
	m, err := b.st.Message(chatJID, msgID)
	if err != nil || m == nil {
		return nil, nil, errors.New("mensagem não encontrada")
	}
	if m.Type == model.TypeRevoked {
		return nil, nil, model.ErrPinRevoked
	}
	return m, ps, nil
}

func (b *Backend) PinMessage(chatJID, msgID string, secs int) error {
	if !slices.Contains(model.PinDurations, secs) {
		return model.ErrPinDuration
	}
	return b.setPin(chatJID, msgID, secs)
}

func (b *Backend) UnpinMessage(chatJID, msgID string) error { return b.setPin(chatJID, msgID, 0) }

func (b *Backend) setPin(chatJID, msgID string, secs int) error {
	_, ps, err := b.target(chatJID, msgID)
	if err != nil {
		return err
	}
	b.mu.Lock()
	g := b.x.groups[chatJID]
	denied := g != nil && g.locked && !g.isAdmin(selfJID)
	b.mu.Unlock()
	if denied {
		return model.ErrPinAdmin
	}
	before, err := ps.PinRows(chatJID)
	if err != nil {
		return err
	}
	now := time.Now()
	p := model.Pin{ChatJID: chatJID, MsgID: msgID, By: selfJID, TS: now.UnixMilli(), Pinned: secs > 0}
	for _, r := range before { // sempre depois da última ação gravada (ordem das fixadas)
		p.TS = max(p.TS, r.TS+1)
	}
	if secs > 0 {
		p.Until = now.Unix() + int64(secs)
	}
	if _, err := ps.ApplyPin(p); err != nil {
		return err
	}
	b.emit(model.EvPins{ChatJID: chatJID})
	if err := b.begin(nil, "pinmsg", 150); err != nil {
		_ = ps.RestorePins(chatJID, before)
		b.emit(model.EvPins{ChatJID: chatJID})
		return err
	}
	if secs > 0 {
		b.system(chatJID, "Você fixou uma mensagem")
	}
	return nil
}

func (b *Backend) KeepMessage(chatJID, msgID string, keep bool) error {
	m, ps, err := b.target(chatJID, msgID)
	if err != nil {
		return err
	}
	old, err := ps.KeepOf(chatJID, msgID)
	if err != nil {
		return err
	}
	if old == nil {
		return model.ErrNotEphemeral
	}
	nk := model.Keep{ChatJID: chatJID, MsgID: msgID, By: selfJID, TS: time.Now().UnixMilli(), Kept: keep}
	switch {
	case keep && old.Locked && !m.FromMe:
		return model.ErrKeepLocked
	case !keep && m.FromMe:
		nk.Locked = true // quem enviou desfez: ninguém mais guarda
	case !keep && old.Kept && old.By != selfJID:
		return errors.New("só quem guardou ou quem enviou a mensagem pode desfazer")
	}
	if _, err := ps.ApplyKeep(nk, true); err != nil {
		return err
	}
	b.emit(model.EvMessageChanged{ChatJID: chatJID, ID: msgID})
	if err := b.begin(nil, "keep", 150); err != nil {
		_, _ = ps.ApplyKeep(*old, true)
		b.emit(model.EvMessageChanged{ChatJID: chatJID, ID: msgID})
		return err
	}
	return nil
}

// seedPins (uma vez por banco): duas fixadas no grupo da família e, na conversa com
// mensagens temporárias (Rafael), as últimas mensagens temporárias com uma guardada.
func (b *Backend) seedPins() {
	ps := b.pinStore()
	if ps == nil {
		return
	}
	if v, _ := b.st.Setting(setDemoPins); v != "" {
		return
	}
	now := time.Now()
	ms, _ := b.st.MessagesBefore(groups[0].jid, nil, 120)
	n := 0
	for i := 0; i < len(ms) && n < 2; i++ {
		m := &ms[i]
		if m.FromMe || m.Type != model.TypeText || len(m.Text) < 20 {
			continue
		}
		at := now.Add(-time.Duration(3-n) * time.Hour)
		_, _ = ps.ApplyPin(model.Pin{ChatJID: m.ChatJID, MsgID: m.ID, By: m.SenderJID, TS: at.UnixMilli(),
			Until: at.Unix() + int64(model.PinDurations[1]), Pinned: true})
		n++
	}
	ms, _ = b.st.MessagesBefore(people[3].jid, nil, 6)
	kept := false
	for i := len(ms) - 1; i >= 0; i-- {
		m := &ms[i]
		if m.Type == model.TypeSystem {
			continue
		}
		_ = ps.MarkEphemeral(m.ChatJID, m.ID)
		if !kept && !m.FromMe && m.Type == model.TypeText {
			_, _ = ps.ApplyKeep(model.Keep{ChatJID: m.ChatJID, MsgID: m.ID, By: selfJID, TS: now.UnixMilli(), Kept: true}, true)
			kept = true
		}
	}
	_ = b.st.SetSetting(setDemoPins, "1")
}
