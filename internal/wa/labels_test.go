package wa

import (
	"errors"
	"fmt"
	"testing"

	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waServerSync"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/model"
)

func labelEdit(id, name string, color int32, typ waSyncAction.LabelEditAction_ListType, deleted bool) *events.LabelEdit {
	return &events.LabelEdit{LabelID: id, Timestamp: tTS, Action: &waSyncAction.LabelEditAction{
		Name: proto.String(name), Color: proto.Int32(color), Type: typ.Enum(), Deleted: proto.Bool(deleted)}}
}

func labelChat(j types.JID, id string, on bool) *events.LabelAssociationChat {
	return &events.LabelAssociationChat{JID: j, LabelID: id, Timestamp: tTS,
		Action: &waSyncAction.LabelAssociationAction{Labeled: proto.Bool(on)}}
}

func labelNames(t *testing.T, c *Client) string {
	t.Helper()
	ls, err := c.Labels()
	must(t, err)
	var out []string
	for _, l := range ls {
		out = append(out, fmt.Sprintf("%s:%s:%d:%d", l.ID, l.Name, l.Color, l.Count))
	}
	return fmt.Sprint(out)
}

func chatLabels(t *testing.T, c *Client, j types.JID) string {
	t.Helper()
	cl, err := c.ChatLabels()
	must(t, err)
	return fmt.Sprint(cl[j.String()])
}

func evLabels(l *evLog) int {
	return l.count(func(e model.Event) bool { _, ok := e.(model.EvLabels); return ok })
}

// Recebidas do celular: etiqueta, marcação por LID, listas do sistema ignoradas, exclusão.
func TestLabelsReceived(t *testing.T) {
	e := newIT(t)
	c := e.c
	must(t, e.st.EnsureChat(itCarla.String(), "Carla", false))
	must(t, e.st.EnsureChat(tAna.String(), "Ana", false))
	e.inject(
		labelEdit("1", "Trabalho", 0, waSyncAction.LabelEditAction_CUSTOM, false),
		labelEdit("3", "Clientes", 4, waSyncAction.LabelEditAction_NONE, false), // Business, sem tipo
		labelEdit("5", "Não lidas", 0, waSyncAction.LabelEditAction_UNREAD, false),
		labelEdit("6", "Grupos", 0, waSyncAction.LabelEditAction_GROUPS, false),
		labelEdit("7", "Favoritos", 0, waSyncAction.LabelEditAction_FAVORITES, false),
		labelEdit("8", "Comunidades", 0, waSyncAction.LabelEditAction_COMMUNITY, false),
		labelChat(itCarlaL, "1", true), // LID → número
		labelChat(tAna, "1", true),
		labelChat(tAna, "5", true), // lista do sistema: não aparece
	)
	if got := labelNames(t, c); got != "[1:Trabalho:0:2 3:Clientes:4:0]" {
		t.Fatalf("etiquetas recebidas: %s", got)
	}
	if got := chatLabels(t, c, itCarla); got != "[1]" {
		t.Fatalf("marcação pelo LID: %s", got)
	}
	if got := chatLabels(t, c, tAna); got != "[1]" {
		t.Fatalf("lista do sistema apareceu: %s", got)
	}
	if evLabels(e.log) == 0 {
		t.Fatal("sem EvLabels")
	}
	// renomeada, desmarcada e excluída pelo celular
	e.inject(labelEdit("1", "Serviço", 2, waSyncAction.LabelEditAction_CUSTOM, false), labelChat(tAna, "1", false))
	if got := labelNames(t, c); got != "[1:Serviço:2:1 3:Clientes:4:0]" {
		t.Fatalf("renomear/desmarcar: %s", got)
	}
	e.inject(labelEdit("1", "Serviço", 2, waSyncAction.LabelEditAction_CUSTOM, true))
	if got := labelNames(t, c); got != "[3:Clientes:4:0]" || chatLabels(t, c, itCarla) != "[]" {
		t.Fatalf("exclusão: %s %s", got, chatLabels(t, c, itCarla))
	}

	// sincronização completa (snapshot lido por readLabels): última mutação de cada índice
	set := func(idx []string, v *waSyncAction.SyncActionValue) appstate.Mutation {
		return appstate.Mutation{Operation: waServerSync.SyncdMutation_SET, Index: idx, Action: v}
	}
	edit := func(name string, typ waSyncAction.LabelEditAction_ListType) *waSyncAction.SyncActionValue {
		return &waSyncAction.SyncActionValue{LabelEditAction: &waSyncAction.LabelEditAction{
			Name: proto.String(name), Color: proto.Int32(3), Type: typ.Enum()}}
	}
	assoc := &waSyncAction.SyncActionValue{LabelAssociationAction: &waSyncAction.LabelAssociationAction{Labeled: proto.Bool(true)}}
	changed := c.applyLabelMutations([]appstate.Mutation{
		set([]string{appstate.IndexLabelAssociationChat, "20", itCarlaL.String()}, assoc), // marcação antes da etiqueta
		set([]string{appstate.IndexLabelEdit, "20"}, edit("Pagar", waSyncAction.LabelEditAction_CUSTOM)),
		set([]string{appstate.IndexLabelEdit, "21"}, edit("Rascunho", waSyncAction.LabelEditAction_CUSTOM)),
		{Operation: waServerSync.SyncdMutation_REMOVE, Index: []string{appstate.IndexLabelEdit, "21"}},
		set([]string{appstate.IndexLabelEdit, "22"}, edit("Não lidas", waSyncAction.LabelEditAction_UNREAD)),
		set([]string{appstate.IndexLabelAssociationChat, "22", tAna.String()}, assoc),
	})
	if !changed || labelNames(t, c) != "[3:Clientes:4:0 20:Pagar:3:1]" || chatLabels(t, c, itCarla) != "[20]" ||
		chatLabels(t, c, tAna) != "[]" {
		t.Fatalf("snapshot: %s carla=%s ana=%s", labelNames(t, c), chatLabels(t, c, itCarla), chatLabels(t, c, tAna))
	}

	// apagar a conversa apaga a marcação
	e.inject(&events.DeleteChat{JID: itCarla, Timestamp: tTS, Action: &waSyncAction.DeleteChatAction{}})
	if got := labelNames(t, c); got != "[3:Clientes:4:0 20:Pagar:3:0]" {
		t.Fatalf("conversa apagada continua contada: %s", got)
	}

	// troca de conta apaga as etiquetas
	must(t, e.st.SetSetting(settingAccount, tMe.String()))
	c.checkAccount(types.NewJID("5511900001111", types.DefaultUserServer), false)
	if got := labelNames(t, c); got != "[]" {
		t.Fatalf("troca de conta: %s", got)
	}
}

// Enviadas: patch com tipo CUSTOM, marcação pelo número, e falha de envio sem perda local.
func TestLabelsSent(t *testing.T) {
	e := newIT(t)
	c := e.c
	must(t, e.st.EnsureChat(itCarla.String(), "Carla", false))
	// uma etiqueta e uma lista do sistema vindas do celular: o id novo não colide com elas
	e.inject(labelEdit("4", "Família", 1, waSyncAction.LabelEditAction_CUSTOM, false),
		labelEdit("9", "Favoritos", 0, waSyncAction.LabelEditAction_FAVORITES, false))

	var sent []appstate.PatchInfo
	var fail error
	h := func(p appstate.PatchInfo) error { sent = append(sent, p); return fail }
	labelSendHook.Store(&h)
	t.Cleanup(func() { labelSendHook.Store(nil) })

	id, err := c.CreateLabel("  Viagem ", 3)
	must(t, err)
	if id != "10" {
		t.Fatalf("id novo %s (esperado 10, acima da lista do sistema 9)", id)
	}
	if len(sent) != 1 {
		t.Fatalf("%d patches", len(sent))
	}
	mu := sent[0].Mutations[0]
	act := mu.Value.GetLabelEditAction()
	if sent[0].Type != appstate.WAPatchRegular || fmt.Sprint(mu.Index) != "[label_edit 10]" || act.GetName() != "Viagem" ||
		act.GetColor() != 3 || act.GetType() != waSyncAction.LabelEditAction_CUSTOM || act.GetDeleted() || act.GetOrderIndex() != 1 {
		t.Fatalf("patch de criação: %v %v", mu.Index, act)
	}

	must(t, c.SetChatLabel(itCarlaL.String(), id, true)) // a interface pode mandar o LID
	mu = sent[1].Mutations[0]
	if fmt.Sprint(mu.Index) != "[label_jid 10 "+itCarla.String()+"]" || !mu.Value.GetLabelAssociationAction().GetLabeled() {
		t.Fatalf("patch da marcação: %v %v", mu.Index, mu.Value)
	}
	if chatLabels(t, c, itCarla) != "[10]" {
		t.Fatal("marcação local")
	}

	must(t, c.EditLabel("4", "Casa", 5))
	act = sent[2].Mutations[0].Value.GetLabelEditAction()
	if act.GetName() != "Casa" || act.GetColor() != 5 || act.GetType() != waSyncAction.LabelEditAction_CUSTOM {
		t.Fatalf("patch de edição: %v", act)
	}
	if err := c.EditLabel("4", "  ", 5); err == nil {
		t.Fatal("nome vazio aceito")
	}
	if err := c.EditLabel("9", "Minha", 5); err == nil {
		t.Fatal("lista do sistema editável")
	}

	// falha de envio: tudo continua valendo aqui
	fail = errors.New("sem rede")
	id2, err := c.CreateLabel("Pagar", 2)
	if !errors.Is(err, model.ErrLabelNotSynced) || id2 == "" {
		t.Fatalf("falha de envio: %q %v", id2, err)
	}
	if err := c.SetChatLabel(itCarla.String(), id2, true); !errors.Is(err, model.ErrLabelNotSynced) {
		t.Fatalf("marcação sem envio: %v", err)
	}
	if err := c.DeleteLabel(id); !errors.Is(err, model.ErrLabelNotSynced) {
		t.Fatalf("exclusão sem envio: %v", err)
	}
	if got := labelNames(t, c); got != "[4:Casa:5:0 11:Pagar:2:1]" || chatLabels(t, c, itCarla) != "[11]" {
		t.Fatalf("estado local depois das falhas: %s %s", got, chatLabels(t, c, itCarla))
	}
	if act := sent[len(sent)-1].Mutations[0].Value.GetLabelEditAction(); !act.GetDeleted() || act.GetName() != "Viagem" {
		t.Fatalf("patch de exclusão: %v", act)
	}

	// sem o gancho, desconectado: o envio real falha sem perder nada
	labelSendHook.Store(nil)
	if err := c.SetChatLabel(itCarla.String(), "4", true); !errors.Is(err, model.ErrLabelNotSynced) {
		t.Fatalf("desconectado: %v", err)
	}
	if chatLabels(t, c, itCarla) != "[4 11]" {
		t.Fatalf("desconectado: %s", chatLabels(t, c, itCarla))
	}
}

// Store sem etiquetas (fakeStore): eventos ignorados, operações com erro claro.
func TestLabelsNoStore(t *testing.T) {
	c, _, l := newTestClient(t)
	c.handleEvent(labelEdit("1", "X", 0, waSyncAction.LabelEditAction_CUSTOM, false))
	c.handleEvent(labelChat(tAna, "1", true))
	if evLabels(l) != 0 {
		t.Fatal("EvLabels sem store de etiquetas")
	}
	if _, err := c.CreateLabel("X", 0); err == nil {
		t.Fatal("CreateLabel sem store")
	}
}
