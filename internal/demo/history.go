package demo

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"whats-go/internal/model"
)

// Histórico sob demanda falso: cada pedido grava, depois de ~1 s, um lote de mensagens
// mais antigas que a primeira da conversa e emite EvHistoryLoaded. Depois de histBatches
// lotes por conversa, responde que não há mais nada. Erro injetado (FailNext("history"))
// chega como resposta com Err, como o tempo esgotado do backend real.

const (
	histBatches = 2
	histDelay   = 1000 * time.Millisecond
)

type histState struct {
	mu   sync.Mutex
	busy map[string]bool
	sent map[string]int // lotes já entregues por conversa
}

func (b *Backend) hist() *histState {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.hs == nil {
		b.hs = &histState{busy: map[string]bool{}, sent: map[string]int{}}
	}
	return b.hs
}

var histLines = []string{
	"Lembra daquela viagem? Foi demais", "Achei umas fotos antigas aqui", "Kkkkk verdade",
	"Vamos marcar de novo", "Saudade disso", "Me manda o endereço depois", "Combinado!",
	"Tá bom, falo com você amanhã", "Olha isso que eu encontrei", "Nossa, faz tempo hein",
	"Feliz aniversário!! 🎉", "Obrigado! ❤️", "Chegou bem?", "Cheguei sim, tudo certo",
}

// RequestHistory (op "history").
func (b *Backend) RequestHistory(ctx context.Context, chatJID string, count int) error {
	injected := b.check("history")
	ms, err := b.st.MessagesAfter(chatJID, model.Cursor{TS: -1 << 62}, 1)
	if err != nil {
		return err
	}
	if len(ms) == 0 {
		return errors.New("a conversa não tem mensagens neste computador para servir de referência ao pedido")
	}
	if count <= 0 || count > 100 {
		count = 50
	}
	h := b.hist()
	h.mu.Lock()
	if h.busy[chatJID] {
		h.mu.Unlock()
		return nil
	}
	h.busy[chatJID] = true
	h.mu.Unlock()
	first := ms[0]
	b.after(histDelay, func() {
		ev := model.EvHistoryLoaded{ChatJID: chatJID}
		h.mu.Lock()
		n := h.sent[chatJID]
		h.mu.Unlock()
		switch {
		case injected != nil:
			ev.Err = injected.Error()
		case n < histBatches:
			ev.Added = b.histBatch(chatJID, first, count, n)
			h.mu.Lock()
			h.sent[chatJID]++
			h.mu.Unlock()
		}
		h.mu.Lock()
		delete(h.busy, chatJID)
		h.mu.Unlock()
		if ev.Added > 0 {
			b.emit(model.EvChat{JID: chatJID})
		}
		b.emit(ev)
	})
	return nil
}

// histBatch grava count mensagens antes de first (uma a cada ~40 min) e devolve quantas gravou.
func (b *Backend) histBatch(chat string, first model.Message, count, batch int) int {
	isGroup := false
	var members []model.Participant
	b.mu.Lock()
	if g := b.x.groups[chat]; g != nil {
		isGroup = true
		for _, p := range g.members {
			if p.JID != selfJID {
				members = append(members, p)
			}
		}
	}
	b.mu.Unlock()
	out := make([]*model.Message, 0, count)
	for i := range count {
		k := count - i // k = 1 é a mais próxima de first
		m := &model.Message{
			ChatJID: chat, ID: fmt.Sprintf("3EB0HIST%02d%04d%s", batch, k, first.ID[max(len(first.ID)-6, 0):]),
			TS: first.TS - int64(k)*2400, Type: model.TypeText,
			Text: fmt.Sprintf("%s (lote %d, nº %d)", histLines[(k+batch*7)%len(histLines)], batch+1, k),
		}
		if k%3 == 0 {
			m.FromMe, m.SenderJID, m.SenderName, m.Status = true, selfJID, "Você", model.StatusRead
		} else if isGroup && len(members) > 0 {
			p := members[k%len(members)]
			m.SenderJID, m.SenderName = p.JID, p.Name
		} else {
			m.SenderJID, m.SenderName = chat, b.DisplayName(chat)
		}
		out = append(out, m)
	}
	if err := b.st.PutMessages(out); err != nil {
		return 0
	}
	return len(out)
}
