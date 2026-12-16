package store

import (
	"testing"
	"time"

	"whats-go/internal/model"
)

func pinIDs(ps []model.Pin) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.MsgID
	}
	return out
}

func TestPinsLimitOrderExpiry(t *testing.T) {
	s := newStore(t)
	now := time.Now().Unix()
	for i, id := range []string{"a", "b", "c", "d", "e"} {
		_, err := s.PutMessage(msg(chatA, id, int64(100+i), id), true, false)
		must(t, err)
	}
	pin := func(id string, ts int64, until int64) bool {
		ch, err := s.ApplyPin(model.Pin{ChatJID: chatA, MsgID: id, By: chatA, TS: ts, Until: until, Pinned: true})
		must(t, err)
		return ch
	}
	pin("a", 1000, now+3600)
	pin("b", 2000, now+3600)
	pin("c", 3000, now+3600)
	ps, err := s.Pins(chatA, now)
	must(t, err)
	eq(t, pinIDs(ps), []string{"c", "b", "a"})

	// a quarta substitui a mais antiga, que não volta quando outra é desafixada
	pin("d", 4000, now+3600)
	ps, _ = s.Pins(chatA, now)
	eq(t, pinIDs(ps), []string{"d", "c", "b"})
	_, err = s.ApplyPin(model.Pin{ChatJID: chatA, MsgID: "c", TS: 5000})
	must(t, err)
	ps, _ = s.Pins(chatA, now)
	eq(t, pinIDs(ps), []string{"d", "b"})

	// ação mais velha que a gravada é ignorada (chegou fora de ordem)
	if pin("c", 4500, now+3600) {
		t.Fatal("fixação mais velha que a desafixação foi aplicada")
	}
	// repetir a mesma ação não muda nada
	if pin("d", 4000, now+3600) {
		t.Fatal("ação repetida marcou mudança")
	}

	// vencida não aparece
	pin("e", 6000, now-1)
	ps, _ = s.Pins(chatA, now)
	eq(t, pinIDs(ps), []string{"d", "b"})
	ps, _ = s.Pins(chatA, now+7200)
	eq(t, pinIDs(ps), []string{})
}

func TestPinsGoneWithMessage(t *testing.T) {
	s := newStore(t)
	now := time.Now().Unix()
	for _, id := range []string{"a", "b", "c"} {
		_, err := s.PutMessage(msg(chatA, id, 100, id), true, false)
		must(t, err)
		_, err = s.ApplyPin(model.Pin{ChatJID: chatA, MsgID: id, TS: 1, Until: now + 60, Pinned: true})
		must(t, err)
	}
	// fixada antes de a mensagem chegar (histórico): só aparece com a mensagem
	_, err := s.ApplyPin(model.Pin{ChatJID: chatB, MsgID: "x", TS: 1, Until: now + 60, Pinned: true})
	must(t, err)
	ps, _ := s.Pins(chatB, now)
	eq(t, pinIDs(ps), []string{})
	_, err = s.PutMessage(msg(chatB, "x", 100, "x"), true, false)
	must(t, err)
	ps, _ = s.Pins(chatB, now)
	eq(t, pinIDs(ps), []string{"x"})

	// apagada para mim: some
	must(t, s.DeleteMessage(chatA, "a"))
	// apagada para todos: some
	m, _ := s.Message(chatA, "b")
	m.Type, m.Text = model.TypeRevoked, ""
	must(t, s.UpdateMessage(m))
	ps, _ = s.Pins(chatA, now)
	eq(t, pinIDs(ps), []string{"c"})
	rows, _ := s.PinRows(chatA)
	eq(t, pinIDs(rows), []string{"c"})
	// limpar a conversa leva o resto
	must(t, s.ClearChat(chatA))
	rows, _ = s.PinRows(chatA)
	eq(t, pinIDs(rows), []string{})
}

func TestPinsRestore(t *testing.T) {
	s := newStore(t)
	now := time.Now().Unix()
	for _, id := range []string{"a", "b"} {
		_, err := s.PutMessage(msg(chatA, id, 100, id), true, false)
		must(t, err)
	}
	_, err := s.ApplyPin(model.Pin{ChatJID: chatA, MsgID: "a", TS: 1, Until: now + 60, Pinned: true})
	must(t, err)
	before, _ := s.PinRows(chatA)
	_, err = s.ApplyPin(model.Pin{ChatJID: chatA, MsgID: "b", TS: 2, Until: now + 60, Pinned: true})
	must(t, err)
	_, err = s.ApplyPin(model.Pin{ChatJID: chatA, MsgID: "a", TS: 3})
	must(t, err)
	must(t, s.RestorePins(chatA, before))
	ps, _ := s.Pins(chatA, now)
	eq(t, pinIDs(ps), []string{"a"})
}

func TestKeep(t *testing.T) {
	s := newStore(t)
	_, err := s.PutMessage(msg(chatA, "t1", 100, "temporária"), true, false)
	must(t, err)
	k, err := s.KeepOf(chatA, "t1")
	must(t, err)
	if k != nil {
		t.Fatal("mensagem comum vista como temporária")
	}
	must(t, s.MarkEphemeral(chatA, "t1"))
	must(t, s.MarkEphemeral(chatA, "t1")) // repetir não muda nada
	k, _ = s.KeepOf(chatA, "t1")
	if k == nil || k.Kept || k.TS != 0 {
		t.Fatalf("temporária: %+v", k)
	}
	ch, err := s.ApplyKeep(model.Keep{ChatJID: chatA, MsgID: "t1", By: chatB, TS: 10, Kept: true}, false)
	must(t, err)
	if !ch {
		t.Fatal("guardar não mudou nada")
	}
	// marcar de novo não apaga o estado
	must(t, s.MarkEphemeral(chatA, "t1"))
	ids, _ := s.KeptIDs(chatA)
	eq(t, ids, []string{"t1"})
	// ação velha é ignorada; force (desfazer falha de envio) vale sempre
	if ch, _ := s.ApplyKeep(model.Keep{ChatJID: chatA, MsgID: "t1", TS: 5}, false); ch {
		t.Fatal("ação velha aplicada")
	}
	if ch, _ := s.ApplyKeep(model.Keep{ChatJID: chatA, MsgID: "t1", TS: 0}, true); !ch {
		t.Fatal("force não aplicado")
	}
	ids, _ = s.KeptIDs(chatA)
	eq(t, ids, []string{})
	// sem linha prévia: guardar cria (histórico com keepInChat)
	_, err = s.ApplyKeep(model.Keep{ChatJID: chatA, MsgID: "t2", By: chatA, TS: 1, Kept: true, Locked: false}, false)
	must(t, err)
	if k, _ := s.KeepOf(chatA, "t2"); k == nil || !k.Kept || k.By != chatA {
		t.Fatalf("t2: %+v", k)
	}
	// apagar a mensagem leva a linha junto
	must(t, s.DeleteMessage(chatA, "t1"))
	if k, _ := s.KeepOf(chatA, "t1"); k != nil {
		t.Fatal("linha de temporária ficou depois de apagar a mensagem")
	}
}
