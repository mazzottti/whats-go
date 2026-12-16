package wa

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/model"
)

func noteEvt(index []string, chat string, text string, created int64, deleted bool) *events.AppState {
	return &events.AppState{Index: index, SyncActionValue: &waSyncAction.SyncActionValue{
		NoteEditAction: &waSyncAction.NoteEditAction{
			Type:                waSyncAction.NoteEditAction_UNSTRUCTURED.Enum(),
			ChatJID:             proto.String(chat),
			CreatedAt:           proto.Int64(created),
			Deleted:             proto.Bool(deleted),
			UnstructuredContent: proto.String(text),
		},
	}}
}

func TestContactNoteFromPhone(t *testing.T) {
	e := newIT(t)
	must(t, e.st.EnsureChat(tAna.String(), "Ana", false))
	must(t, e.st.EnsureChat(itCarla.String(), "Carla", false))
	must(t, e.st.EnsureChat(tGroup.String(), "Família", true))
	note := func(j types.JID) string {
		t.Helper()
		n, err := e.st.ContactNote(j.String())
		must(t, err)
		if n == nil {
			return ""
		}
		return n.Text
	}
	evs := func(j types.JID) int {
		return countEv(e.log, func(ev model.EvContactNote) bool { return ev.ChatJID == j.String() })
	}

	e.inject(noteEvt([]string{"note_edit", "n1"}, tAna.String(), "Dono da oficina", 1, false))
	if note(tAna) != "Dono da oficina" || evs(tAna) != 1 {
		t.Fatalf("nota da Ana: %q (%d eventos)", note(tAna), evs(tAna))
	}
	// LID com número conhecido: vai para a conversa do número; grupo também vale
	e.inject(noteEvt([]string{"note_edit", "n2"}, itCarlaL.String(), "Carla do LID", 1, false))
	e.inject(noteEvt([]string{"note_edit", "n3"}, tGroup.String(), "Grupo da família", 1, false))
	if note(itCarla) != "Carla do LID" || note(tGroup) != "Grupo da família" {
		t.Fatalf("LID/grupo: %q %q", note(itCarla), note(tGroup))
	}
	if n, _ := e.st.ContactNote(itCarlaL.String()); n != nil {
		t.Fatal("nota gravada no LID cru")
	}

	// ignoradas: conversa desconhecida, outro tipo, sem chatJID, índice com outro JID
	e.inject(noteEvt([]string{"note_edit", "n4"}, tBeto.String(), "Beto", 1, false))
	st := noteEvt([]string{"note_edit", "n5"}, tAna.String(), "estruturada", 2, false)
	st.NoteEditAction.Type = waSyncAction.NoteEditAction_STRUCTURED.Enum()
	e.inject(st)
	e.inject(noteEvt([]string{"note_edit", "n6"}, "", "sem conversa", 2, false))
	e.inject(noteEvt([]string{"note_edit", tBeto.String()}, tAna.String(), "índice de outro", 2, false))
	// outro índice do app state com NoteEditAction não é nota
	e.inject(noteEvt([]string{"star", "x"}, tAna.String(), "não é nota", 2, false))
	if n, _ := e.st.ContactNote(tBeto.String()); n != nil || note(tAna) != "Dono da oficina" {
		t.Fatalf("nota que devia ser ignorada foi aplicada: Ana=%q", note(tAna))
	}

	// editada aqui; a mesma versão entregue de novo não desfaz; versão nova vale
	if _, err := e.st.SetContactNote(tAna.String(), "Editada aqui", 5); err != nil {
		t.Fatal(err)
	}
	e.inject(noteEvt([]string{"note_edit", "n1"}, tAna.String(), "Dono da oficina", 1, false))
	if note(tAna) != "Editada aqui" {
		t.Fatalf("versão repetida sobrescreveu: %q", note(tAna))
	}
	e.inject(noteEvt([]string{"note_edit", "n1"}, tAna.String(), "Dono da Oficina Central", 3, false))
	if note(tAna) != "Dono da Oficina Central" {
		t.Fatalf("versão nova não aplicada: %q", note(tAna))
	}
	// apagada no celular
	e.inject(noteEvt([]string{"note_edit", "n1"}, tAna.String(), "", 4, true))
	if note(tAna) != "" {
		t.Fatalf("apagada no celular continuou: %q", note(tAna))
	}

	// troca de conta apaga todas
	must(t, e.st.SetSetting(settingAccount, tMe.String()))
	e.c.checkAccount(types.NewJID("5511911112222", types.DefaultUserServer), false)
	if note(itCarla) != "" || note(tGroup) != "" {
		t.Fatal("troca de conta deixou notas")
	}
	if countEv(e.log, func(ev model.EvContactNote) bool { return ev.ChatJID == "" }) == 0 {
		t.Fatal("troca de conta sem EvContactNote")
	}
}

func TestRejectCalls(t *testing.T) {
	e := newIT(t)
	var mu sync.Mutex
	var sent []string // "para|id"
	var fail error
	e.c.ct.rejectSend = func(ctx context.Context, from types.JID, id string) error {
		mu.Lock()
		defer mu.Unlock()
		if fail != nil {
			return fail
		}
		sent = append(sent, from.String()+"|"+id)
		return nil
	}
	nSent := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(sent)
	}
	now := time.Now()
	offer := func(from types.JID, id string, ts time.Time) *events.CallOffer {
		return &events.CallOffer{BasicCallMeta: types.BasicCallMeta{From: from, CallCreator: from, CallID: id, Timestamp: ts}}
	}
	term := func(from types.JID, id string) *events.CallTerminate {
		return &events.CallTerminate{BasicCallMeta: types.BasicCallMeta{From: from, CallID: id}, Reason: "timeout"}
	}

	// desligado (padrão): não recusa; vira perdida
	e.inject(offer(tAna, "r0", now), term(tAna, "r0"))
	if nSent() != 0 {
		t.Fatal("recusou com a opção desligada")
	}
	if m := e.msg(tAna, "call-r0"); m == nil || m.Text != "Chamada de voz perdida" {
		t.Fatalf("chamada perdida com a opção desligada: %+v", m)
	}

	must(t, e.st.SetSetting(model.SetRejectCalls, "1"))
	// ao vivo: recusa uma vez, mesmo com a oferta repetida; o fim não troca o aviso
	e.inject(offer(tAna, "r1", now), offer(tAna, "r1", now), term(tAna, "r1"))
	if nSent() != 1 || sent[0] != tAna.String()+"|r1" {
		t.Fatalf("recusas: %v", sent)
	}
	if m := e.msg(tAna, "call-r1"); m == nil || m.Type != model.TypeSystem || m.Text != "Chamada de voz recusada" {
		t.Fatalf("aviso da chamada recusada: %+v", m)
	}
	// LID com número: recusa para o LID, aviso na conversa do número
	lid := &events.CallOffer{BasicCallMeta: types.BasicCallMeta{From: itCarlaL, CallCreator: itCarlaL, CallCreatorAlt: itCarla, CallID: "r2", Timestamp: now}}
	e.inject(lid)
	if nSent() != 2 || sent[1] != itCarlaL.String()+"|r2" || e.msg(itCarla, "call-r2") == nil || e.chat(itCarlaL) != nil {
		t.Fatalf("chamada de LID: %v", sent)
	}

	// não recusa: oferta antiga (reconexão), de grupo, minha
	e.inject(offer(tBeto, "r3", now.Add(-5*time.Minute)))
	grp := offer(tBeto, "r4", now)
	grp.GroupJID = tGroup
	e.inject(grp)
	e.inject(offer(tMe, "r5", now))
	if nSent() != 2 {
		t.Fatalf("recusou o que não devia: %v", sent)
	}
	if e.msg(tBeto, "call-r3") != nil {
		t.Fatal("oferta antiga virou aviso de recusada")
	}

	// falha de rede: só log; a chamada segue e vira perdida
	mu.Lock()
	fail = errors.New("sem rede")
	mu.Unlock()
	e.inject(offer(tAna, "r6", now), term(tAna, "r6"))
	if m := e.msg(tAna, "call-r6"); m == nil || m.Text != "Chamada de voz perdida" {
		t.Fatalf("falha ao recusar: %+v", m)
	}
}
