package wa

// Etiquetas das conversas (model.Labels): as "listas" do WhatsApp, no app state.
//
// Recebidas: label_edit (LabelEditAction: nome, cor, tipo da lista, excluída) e label_jid
// (LabelAssociationAction: conversa marcada) chegam como events.LabelEdit e
// events.LabelAssociationChat. Na sincronização completa a whatsmeow não emite eventos
// (EmitAppStateEventsOnFullSync = false, ver client.go); por isso, ao fim da sincronização
// completa de cada coleção "regular*", readLabels baixa o snapshot dela só para leitura (como
// readPhoneFavorites, sem mexer no estado de sincronização da whatsmeow) e aplica as etiquetas.
// Numa conta pareada antes de existirem etiquetas aqui essa sincronização não se repete:
// schedulePhoneSync faz a mesma leitura uma vez por conta.
// O app state só vem dos meus próprios aparelhos (cifrado com as chaves da conta): não há
// outro autor a validar.
//
// Listas do sistema (não lidas, grupos, favoritos, comunidades etc.) também são label_edit: ficam
// no banco como ocultas (o id fica reservado e as marcações delas não aparecem). Só os tipos
// CUSTOM (listas criadas pelo usuário), PREDEFINED e NONE (etiquetas do WhatsApp Business, sem
// tipo) aparecem como etiqueta.
//
// Enviadas: tudo vale primeiro no banco; depois vai o patch. Se o envio falhar, a mudança
// continua valendo aqui e o erro satisfaz errors.Is(err, model.ErrLabelNotSynced).
// SUPOSIÇÕES (só a conta real confirma): appstate.BuildLabelEdit não define o tipo da lista,
// então buildLabelEdit acrescenta type (CUSTOM nas criadas aqui; o tipo recebido nas demais) e
// orderIndex; o id de uma etiqueta nova é o maior id já visto neste banco + 1 (o celular faz o
// mesmo; duas criações simultâneas sem conexão poderiam colidir); a conversa vai com o JID de
// número, como em fixar/arquivar.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waServerSync"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/model"
)

var _ model.Labels = (*Client)(nil)

var (
	errNoLabelStore = errors.New("este banco não guarda etiquetas")
	errLabelName    = errors.New("dê um nome à etiqueta")
	errLabelGone    = errors.New("a etiqueta não existe mais")
)

// labelSendHook substitui o envio dos patches de etiqueta nos testes.
var labelSendHook atomic.Pointer[func(appstate.PatchInfo) error]

func (c *Client) labelStore() (model.LabelStore, error) {
	if ls, ok := c.store.(model.LabelStore); ok {
		return ls, nil
	}
	return nil, errNoLabelStore
}

// userList diz se o tipo de lista aparece como etiqueta.
func userList(t waSyncAction.LabelEditAction_ListType) bool {
	switch t {
	case waSyncAction.LabelEditAction_NONE, waSyncAction.LabelEditAction_PREDEFINED, waSyncAction.LabelEditAction_CUSTOM:
		return true
	}
	return false
}

// --- recebidas -------------------------------------------------------------------

// labelEvent trata os eventos de etiqueta da whatsmeow (chamado por handleEvent).
func (c *Client) labelEvent(raw any) {
	switch evt := raw.(type) {
	case *events.LabelEdit:
		if c.applyLabelEdit(evt.LabelID, evt.Action) {
			c.emit(model.EvLabels{})
		}
	case *events.LabelAssociationChat:
		if c.applyLabelChat(evt.JID, evt.LabelID, evt.Action.GetLabeled()) {
			c.emit(model.EvLabels{})
		}
	case *events.AppStateSyncComplete:
		switch evt.Name {
		case appstate.WAPatchRegular, appstate.WAPatchRegularLow, appstate.WAPatchRegularHigh:
			go func() {
				ctx, cancel := context.WithTimeout(c.baseCtx, 2*time.Minute)
				defer cancel()
				c.readLabels(ctx, evt.Name)
			}()
		}
	}
}

// applyLabelEdit grava (ou apaga) a etiqueta. act nil = removida.
func (c *Client) applyLabelEdit(id string, act *waSyncAction.LabelEditAction) bool {
	ls, err := c.labelStore()
	if err != nil || id == "" {
		return false
	}
	if act == nil || act.GetDeleted() {
		return ls.DeleteLabel(id) == nil
	}
	l := model.Label{ID: id, Name: strings.TrimSpace(act.GetName()), Color: int(act.GetColor()),
		Kind: int(act.GetType()), Order: int(act.GetOrderIndex())}
	return ls.PutLabel(l, !userList(act.GetType())) == nil
}

// applyLabelChat marca ou desmarca a conversa (LID vira número quando o mapeamento é conhecido).
func (c *Client) applyLabelChat(jid types.JID, id string, on bool) bool {
	ls, err := c.labelStore()
	if err != nil || id == "" || jid.IsEmpty() {
		return false
	}
	return ls.SetChatLabel(c.norm(jid).String(), id, on) == nil
}

// setLabelSync marca que as etiquetas do celular já foram lidas uma vez nesta conta.
const setLabelSync = "wa_labels_synced"

// readAllLabels lê as etiquetas de todas as coleções onde podem estar. false = alguma falhou.
func (c *Client) readAllLabels(ctx context.Context) bool {
	ok := true
	for _, n := range []appstate.WAPatchName{appstate.WAPatchRegular, appstate.WAPatchRegularLow, appstate.WAPatchRegularHigh} {
		ok = c.readLabels(ctx, n) && ok
	}
	return ok
}

// readLabels lê (só leitura) o snapshot da coleção e aplica as etiquetas e marcações dela.
func (c *Client) readLabels(ctx context.Context, name appstate.WAPatchName) bool {
	cli, err := c.readyWA()
	if err != nil {
		return false
	}
	dev := &store.Device{AppStateKeys: cli.Store.AppStateKeys, AppState: noAppStateStore{}}
	proc := appstate.NewProcessor(dev, c.log.Sub("Etiquetas")) // i18n: não traduz
	var muts []appstate.Mutation
	state := appstate.HashState{}
	list, err := cli.DangerousInternals().FetchAppStatePatches(ctx, name, 0, true)
	for page := 0; ; page++ {
		var ms []appstate.Mutation
		if err == nil {
			ms, state, err = proc.DecodePatches(ctx, list, state, false)
		}
		if err != nil {
			c.log.Warnf("etiquetas de %s não lidas: %v", name, err)
			return false
		}
		for _, m := range ms {
			if len(m.Index) > 1 && (m.Index[0] == appstate.IndexLabelEdit || m.Index[0] == appstate.IndexLabelAssociationChat) {
				muts = append(muts, m)
			}
		}
		if !list.HasMorePatches || page >= 50 {
			break
		}
		list, err = cli.DangerousInternals().FetchAppStatePatches(ctx, name, state.Version, false)
	}
	if c.applyLabelMutations(muts) {
		c.emit(model.EvLabels{})
	}
	return true
}

// applyLabelMutations aplica a última mutação de cada índice (etiquetas antes das marcações).
func (c *Client) applyLabelMutations(muts []appstate.Mutation) bool {
	last := map[string]appstate.Mutation{}
	var keys []string
	for _, m := range muts {
		k := strings.Join(m.Index, "\x00")
		if _, ok := last[k]; !ok {
			keys = append(keys, k)
		}
		last[k] = m
	}
	changed := false
	for _, pass := range []string{appstate.IndexLabelEdit, appstate.IndexLabelAssociationChat} {
		for _, k := range keys {
			m := last[k]
			if m.Index[0] != pass {
				continue
			}
			removed := m.Operation == waServerSync.SyncdMutation_REMOVE
			if pass == appstate.IndexLabelEdit {
				act := m.Action.GetLabelEditAction()
				if removed {
					act = nil
				}
				changed = c.applyLabelEdit(m.Index[1], act) || changed
			} else if len(m.Index) > 2 {
				j, err := types.ParseJID(m.Index[2])
				on := !removed && m.Action.GetLabelAssociationAction().GetLabeled()
				changed = err == nil && c.applyLabelChat(j, m.Index[1], on) || changed
			}
		}
	}
	return changed
}

// clearLabels apaga as etiquetas da conta anterior (checkAccount).
func (c *Client) clearLabels() {
	if ls, err := c.labelStore(); err == nil {
		if err := ls.ClearLabels(); err != nil {
			c.log.Warnf("apagando etiquetas da conta anterior: %v", err)
		}
		c.emit(model.EvLabels{})
	}
}

// --- model.Labels ------------------------------------------------------------------

func (c *Client) Labels() ([]model.Label, error) {
	ls, err := c.labelStore()
	if err != nil {
		return nil, err
	}
	return ls.Labels()
}

func (c *Client) ChatLabels() (map[string][]string, error) {
	ls, err := c.labelStore()
	if err != nil {
		return nil, err
	}
	return ls.ChatLabels()
}

// buildLabelEdit é appstate.BuildLabelEdit com o tipo da lista e a posição (ver SUPOSIÇÕES).
func buildLabelEdit(l model.Label, deleted bool) appstate.PatchInfo {
	p := appstate.BuildLabelEdit(l.ID, l.Name, int32(l.Color), deleted)
	act := p.Mutations[0].Value.LabelEditAction
	act.Type = waSyncAction.LabelEditAction_ListType(l.Kind).Enum()
	act.OrderIndex = proto.Int32(int32(l.Order))
	return p
}

// syncLabel envia o patch; a falha não desfaz nada (a mudança já vale aqui).
func (c *Client) syncLabel(p appstate.PatchInfo) error {
	var err error
	if h := labelSendHook.Load(); h != nil {
		err = (*h)(p)
	} else {
		err = c.sendPatch(p)
	}
	if err != nil {
		c.log.Warnf("etiqueta não enviada ao celular: %v", err)
		return fmt.Errorf("%w (%v)", model.ErrLabelNotSynced, err)
	}
	return nil
}

func (c *Client) findLabel(ls model.LabelStore, id string) (model.Label, error) {
	all, err := ls.Labels()
	if err != nil {
		return model.Label{}, err
	}
	for _, l := range all {
		if l.ID == id {
			return l, nil
		}
	}
	return model.Label{}, errLabelGone
}

func (c *Client) CreateLabel(name string, color int) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errLabelName
	}
	ls, err := c.labelStore()
	if err != nil {
		return "", err
	}
	all, err := ls.Labels()
	if err != nil {
		return "", err
	}
	id, err := ls.NewLabelID()
	if err != nil {
		return "", err
	}
	l := model.Label{ID: id, Name: name, Color: color, Kind: int(waSyncAction.LabelEditAction_CUSTOM)}
	for _, o := range all {
		l.Order = max(l.Order, o.Order+1)
	}
	if err := ls.PutLabel(l, false); err != nil {
		return "", err
	}
	c.emit(model.EvLabels{})
	return id, c.syncLabel(buildLabelEdit(l, false))
}

func (c *Client) EditLabel(id, name string, color int) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errLabelName
	}
	ls, err := c.labelStore()
	if err != nil {
		return err
	}
	l, err := c.findLabel(ls, id)
	if err != nil {
		return err
	}
	l.Name, l.Color = name, color
	if err := ls.PutLabel(l, false); err != nil {
		return err
	}
	c.emit(model.EvLabels{})
	return c.syncLabel(buildLabelEdit(l, false))
}

func (c *Client) DeleteLabel(id string) error {
	ls, err := c.labelStore()
	if err != nil {
		return err
	}
	l, err := c.findLabel(ls, id)
	if err != nil {
		return err
	}
	if err := ls.DeleteLabel(id); err != nil {
		return err
	}
	c.emit(model.EvLabels{})
	return c.syncLabel(buildLabelEdit(l, true))
}

func (c *Client) SetChatLabel(chatJID, labelID string, on bool) error {
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	ls, err := c.labelStore()
	if err != nil {
		return err
	}
	if err := ls.SetChatLabel(chat.String(), labelID, on); err != nil {
		return err
	}
	c.emit(model.EvLabels{})
	return c.syncLabel(appstate.BuildLabelChat(chat, labelID, on))
}
