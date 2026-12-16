package demo

import (
	"errors"
	"time"

	"whats-go/internal/model"
)

// Eventos no demo: criar, responder (a minha resposta muda na hora) e cancelar.

var _ model.Events = (*Backend)(nil)

const setDemoEvents = "demo_events_seeded"

func (b *Backend) SendEvent(chatJID string, e model.EventInfo) error {
	if err := b.check("event"); err != nil {
		return err
	}
	if err := e.Validate(); err != nil {
		return err
	}
	e.Canceled, e.Responses = false, nil
	m := b.mine(chatJID, model.TypeEvent, e.Name, model.SendOpts{})
	m.Extra = e.JSON()
	return b.deliver(m)
}

// event busca o evento e devolve o conteúdo já lido.
func (b *Backend) event(chatJID, msgID string) (*model.Message, model.EventInfo, error) {
	m, err := b.st.Message(chatJID, msgID)
	if err != nil || m == nil || m.Type != model.TypeEvent {
		return nil, model.EventInfo{}, errors.New("evento não encontrado")
	}
	e, _ := model.ParseEvent(m)
	return m, e, nil
}

func (b *Backend) saveEvent(m *model.Message, e *model.EventInfo) error {
	m.Extra = e.JSON()
	if err := b.st.UpdateMessage(m); err != nil {
		return err
	}
	b.emit(model.EvMessageChanged{ChatJID: m.ChatJID, ID: m.ID})
	return nil
}

func (b *Backend) RespondEvent(chatJID, msgID string, r model.EventResponse) error {
	if err := b.check("eventresp"); err != nil {
		return err
	}
	m, e, err := b.event(chatJID, msgID)
	switch {
	case err != nil:
		return err
	case e.Canceled:
		return errors.New("este evento foi cancelado")
	case e.Past(time.Now()):
		return errors.New("este evento já aconteceu")
	}
	e.Respond(selfJID, r, time.Now().UnixMilli(), 0)
	return b.saveEvent(m, &e)
}

func (b *Backend) CancelEvent(chatJID, msgID string) error {
	if err := b.check("eventcancel"); err != nil {
		return err
	}
	m, e, err := b.event(chatJID, msgID)
	if err != nil {
		return err
	}
	if !m.FromMe {
		return errors.New("só quem criou o evento pode cancelá-lo")
	}
	e.Canceled = true
	return b.saveEvent(m, &e)
}

// seedEvents cria, uma vez por banco: um evento no grupo da família com respostas, um
// cancelado (meu, para o menu), um já passado na conversa com a Mãe e dois quebrados na
// conversa de robustez. Ficam no meio do histórico (sem mexer na prévia das conversas).
func (b *Backend) seedEvents() {
	if v, _ := b.st.Setting(setDemoEvents); v != "" {
		return
	}
	now := time.Now()
	at := func(days, hour int) int64 {
		y, mo, d := now.AddDate(0, 0, days).Date()
		return time.Date(y, mo, d, hour, 0, 0, 0, time.Local).Unix()
	}
	fam, mae := groups[0].jid, people[0].jid
	resp := func(e *model.EventInfo, r model.EventResponse, idx ...int) {
		for k, i := range idx {
			e.Respond(people[i].jid, r, now.Add(-time.Duration(60-k)*time.Minute).UnixMilli(), 0)
		}
	}
	churras := model.EventInfo{Name: "Churrasco da família", Location: "Rua das Flores, 100",
		Description: "Cada um leva uma bebida", Start: at(5, 12), End: at(5, 18), Guests: true}
	resp(&churras, model.EventGoing, 0, 12, 13)
	resp(&churras, model.EventMaybe, 2)
	resp(&churras, model.EventNotGoing, 6)
	amigo := model.EventInfo{Name: "Amigo secreto", Location: "Casa da vó", Start: at(9, 20), Canceled: true}
	cinema := model.EventInfo{Name: "Cinema", Location: "Shopping Center Norte", Start: at(-2, 19), End: at(-2, 21)}
	cinema.Respond(mae, model.EventGoing, now.Add(-72*time.Hour).UnixMilli(), 0)
	mk := func(chat, id, from string, ts int64, e model.EventInfo) *model.Message {
		m := &model.Message{ChatJID: chat, ID: id, TS: ts, Type: model.TypeEvent, Text: e.Name, Extra: e.JSON()}
		if from == "" {
			m.FromMe, m.SenderJID, m.SenderName, m.Status = true, selfJID, "Você", model.StatusRead
		} else {
			m.SenderJID, m.SenderName = from, b.names[from]
		}
		return m
	}
	base := now.Unix() - 5*3600
	ms := []*model.Message{
		mk(fam, "3EB0DEMOEVT0001", people[1].jid, base+9*60, churras),
		mk(fam, "3EB0DEMOEVT0002", "", base+9*60+30, amigo),
		mk(mae, "3EB0DEMOEVT0003", "", now.Unix()-3*86400, cinema),
		mk(robustJID, "3EB0DEMOEVT0004", robustJID, now.Unix()-3*86400-1700, model.EventInfo{}),
		mk(robustJID, "3EB0DEMOEVT0005", robustJID, now.Unix()-3*86400-1690, model.EventInfo{}),
	}
	ms[3].Text, ms[3].Extra = "Evento com Extra inválido", "not json"
	ms[4].Text, ms[4].Extra = "", `{"start":"x","resp":5}`
	if err := b.st.PutMessages(ms); err == nil {
		_ = b.st.SetSetting(setDemoEvents, "1")
	}
}
