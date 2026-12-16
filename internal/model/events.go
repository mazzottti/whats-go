package model

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"whats-go/internal/i18n"
)

// Eventos (convites com data, local e respostas "vou / talvez / não vou").

// TypeEvent é a mensagem de evento: Text = nome; Extra = EventInfo em JSON (com as respostas).
const TypeEvent MsgType = "event"

// EventResponse é a resposta de uma pessoa ao evento.
type EventResponse string

const (
	EventGoing    EventResponse = "going"
	EventMaybe    EventResponse = "maybe"
	EventNotGoing EventResponse = "not_going"
)

// EventReply é a resposta mais recente de uma pessoa.
type EventReply struct {
	R      EventResponse `json:"r"`
	TS     int64         `json:"ts"`          // unix em milissegundos (vale a mais recente)
	Guests int           `json:"g,omitempty"` // acompanhantes
}

// EventInfo é o conteúdo do evento (Extra da mensagem).
type EventInfo struct {
	Name        string `json:"-"` // fica em Message.Text (a busca acha pelo nome)
	Description string `json:"desc,omitempty"`
	Location    string `json:"loc,omitempty"`
	Start       int64  `json:"start"`         // unix, segundos
	End         int64  `json:"end,omitempty"` // 0 = sem horário de término
	Guests      bool   `json:"guests,omitempty"`
	Reminder    bool   `json:"reminder,omitempty"` // "me lembrar 1 hora antes" (enviado ao WhatsApp)
	Canceled    bool   `json:"canceled,omitempty"`
	// Responses: JID → resposta mais recente.
	Responses map[string]EventReply `json:"resp,omitempty"`
}

// EventReminderOffset é a antecedência do lembrete ("1 hora antes").
const EventReminderOffset = 3600

// ParseEvent lê o evento de uma mensagem. ok=false se o Extra não é um evento válido.
func ParseEvent(m *Message) (EventInfo, bool) {
	var e EventInfo
	if m == nil || m.Type != TypeEvent || json.Unmarshal([]byte(m.Extra), &e) != nil {
		return EventInfo{Name: textOf(m)}, false
	}
	e.Name = m.Text
	return e, true
}

func textOf(m *Message) string {
	if m == nil {
		return ""
	}
	return m.Text
}

// JSON serializa o evento para Message.Extra.
func (e *EventInfo) JSON() string {
	b, _ := json.Marshal(e)
	return string(b)
}

// Validate confere os campos obrigatórios. O texto do erro serve para mostrar ao usuário.
func (e *EventInfo) Validate() error {
	switch {
	case strings.TrimSpace(e.Name) == "":
		return errors.New(i18n.T("o evento precisa de um nome"))
	case e.Start <= 0:
		return errors.New(i18n.T("o evento precisa de data e hora de início"))
	case e.End != 0 && e.End <= e.Start:
		return errors.New(i18n.T("o término precisa ser depois do início"))
	}
	return nil
}

// Respond registra a resposta de jid se for mais recente que a guardada (respostas
// repetidas ou fora de ordem: vale a de maior timestamp). r vazio apaga a resposta.
// Devolve se mudou algo.
func (e *EventInfo) Respond(jid string, r EventResponse, tsMS int64, guests int) bool {
	if jid == "" {
		return false
	}
	old, had := e.Responses[jid]
	if had && tsMS < old.TS {
		return false
	}
	if r == "" {
		if !had {
			return false
		}
		delete(e.Responses, jid)
		return true
	}
	nr := EventReply{R: r, TS: tsMS, Guests: max(guests, 0)}
	if had && old == nr {
		return false
	}
	if e.Responses == nil {
		e.Responses = map[string]EventReply{}
	}
	e.Responses[jid] = nr
	return true
}

// Count devolve quantas pessoas deram a resposta r.
func (e *EventInfo) Count(r EventResponse) int {
	n := 0
	for _, v := range e.Responses {
		if v.R == r {
			n++
		}
	}
	return n
}

// Past diz se o evento já terminou (sem término: depois do início).
func (e *EventInfo) Past(now time.Time) bool {
	end := e.End
	if end == 0 {
		end = e.Start
	}
	return end > 0 && end < now.Unix()
}

// EventText é o evento em texto corrido (encaminhamento): "Evento: nome", data e local.
func EventText(m *Message) string {
	e, _ := ParseEvent(m)
	var b strings.Builder
	b.WriteString("Evento: " + e.Name)
	if e.Canceled {
		b.WriteString(" (cancelado)")
	}
	if e.Start > 0 {
		b.WriteString("\n" + time.Unix(e.Start, 0).Format("02/01/2006 15:04"))
		if e.End > 0 {
			b.WriteString(" a " + time.Unix(e.End, 0).Format("02/01/2006 15:04"))
		}
	}
	if e.Location != "" {
		b.WriteString("\n" + e.Location)
	}
	if e.Description != "" {
		b.WriteString("\n" + e.Description)
	}
	return b.String()
}

// Events é implementado pelos backends que criam e respondem eventos. Opcional: a UI
// testa `backend.(model.Events)`. Os métodos podem bloquear em rede.
type Events interface {
	// SendEvent cria o evento na conversa (valida com EventInfo.Validate).
	SendEvent(chatJID string, e EventInfo) error
	// RespondEvent envia a minha resposta e a grava (emite EvMessageChanged).
	RespondEvent(chatJID, msgID string, r EventResponse) error
	// CancelEvent cancela um evento criado por mim (para todos).
	CancelEvent(chatJID, msgID string) error
}
