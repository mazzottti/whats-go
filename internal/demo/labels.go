package demo

import (
	"errors"
	"fmt"
	"strings"

	"whats-go/internal/model"
)

// Etiquetas (model.Labels) do demo: tudo no store; o "envio ao celular" pode falhar pelo
// gancho FailNext("label", err), como no backend real (a mudança vale e o erro avisa).

var _ model.Labels = (*Backend)(nil)

const setDemoLabels = "demo_labels_seeded"

// labelKindCustom é LabelEditAction_CUSTOM (lista criada pelo usuário).
const labelKindCustom = 5

func (b *Backend) labelStore() (model.LabelStore, error) {
	if ls, ok := b.st.(model.LabelStore); ok {
		return ls, nil
	}
	return nil, errors.New("este banco não guarda etiquetas")
}

// seedLabels cria Trabalho, Família, Pagar e Viagem uma vez por banco, em algumas conversas.
func (b *Backend) seedLabels() {
	ls, err := b.labelStore()
	if err != nil {
		return
	}
	if v, _ := b.st.Setting(setDemoLabels); v != "" {
		return
	}
	seed := []struct {
		name  string
		color int
		chats []string
	}{
		{"Trabalho", 0, []string{groups[1].jid, pj("5511987650002"), pj("5521987650004"), pj("5511987650022")}},
		{"Família", 1, []string{groups[0].jid, pj("5511987650001"), pj("5511987650013"), pj("5511987650014")}},
		{"Pagar", 2, []string{pj("5511987650002"), pj("5511987650022"), pj("5511987650015")}},
		{"Viagem", 3, []string{groups[4].jid, groups[1].jid}},
	}
	for i, s := range seed {
		id, err := ls.NewLabelID()
		if err != nil {
			return
		}
		if ls.PutLabel(model.Label{ID: id, Name: s.name, Color: s.color, Kind: labelKindCustom, Order: i}, false) != nil {
			return
		}
		for _, j := range s.chats {
			_ = ls.SetChatLabel(j, id, true)
		}
	}
	_ = b.st.SetSetting(setDemoLabels, "1")
}

func (b *Backend) Labels() ([]model.Label, error) {
	ls, err := b.labelStore()
	if err != nil {
		return nil, err
	}
	return ls.Labels()
}

func (b *Backend) ChatLabels() (map[string][]string, error) {
	ls, err := b.labelStore()
	if err != nil {
		return nil, err
	}
	return ls.ChatLabels()
}

// labelSynced simula o envio ao celular depois da mudança local.
func (b *Backend) labelSynced() error {
	b.emit(model.EvLabels{})
	if err := b.check("label"); err != nil {
		return fmt.Errorf("%w (%v)", model.ErrLabelNotSynced, err)
	}
	return nil
}

func (b *Backend) findLabel(ls model.LabelStore, id string) (model.Label, error) {
	all, err := ls.Labels()
	if err != nil {
		return model.Label{}, err
	}
	for _, l := range all {
		if l.ID == id {
			return l, nil
		}
	}
	return model.Label{}, errors.New("a etiqueta não existe mais")
}

func (b *Backend) CreateLabel(name string, color int) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("dê um nome à etiqueta")
	}
	ls, err := b.labelStore()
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
	l := model.Label{ID: id, Name: name, Color: color, Kind: labelKindCustom}
	for _, o := range all {
		l.Order = max(l.Order, o.Order+1)
	}
	if err := ls.PutLabel(l, false); err != nil {
		return "", err
	}
	return id, b.labelSynced()
}

func (b *Backend) EditLabel(id, name string, color int) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("dê um nome à etiqueta")
	}
	ls, err := b.labelStore()
	if err != nil {
		return err
	}
	l, err := b.findLabel(ls, id)
	if err != nil {
		return err
	}
	l.Name, l.Color = name, color
	if err := ls.PutLabel(l, false); err != nil {
		return err
	}
	return b.labelSynced()
}

func (b *Backend) DeleteLabel(id string) error {
	ls, err := b.labelStore()
	if err != nil {
		return err
	}
	if err := ls.DeleteLabel(id); err != nil {
		return err
	}
	return b.labelSynced()
}

func (b *Backend) SetChatLabel(chatJID, labelID string, on bool) error {
	ls, err := b.labelStore()
	if err != nil {
		return err
	}
	if err := ls.SetChatLabel(chatJID, labelID, on); err != nil {
		return err
	}
	return b.labelSynced()
}
