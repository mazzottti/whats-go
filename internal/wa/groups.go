package wa

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// GroupInfo consulta o grupo no servidor e atualiza o nome local se mudou.
func (c *Client) GroupInfo(ctx context.Context, jid string) (*model.GroupInfo, error) {
	cli, err := c.connectedWA()
	if err != nil {
		return nil, err
	}
	j, err := parseJID(jid)
	if err != nil {
		return nil, err
	}
	if j.Server != types.GroupServer {
		return nil, fmt.Errorf(i18n.T("%s não é um grupo"), jid)
	}
	gi, err := cli.GetGroupInfo(ctx, j)
	if err != nil {
		return nil, err
	}
	c.updateGroupName(j.String(), gi.Name)
	c.noteGroupEphemeral(j.String(), gi)
	out := &model.GroupInfo{JID: j.String(), Name: gi.Name, Topic: gi.Topic}
	for _, p := range gi.Participants {
		pj := p.JID
		if !p.PhoneNumber.IsEmpty() {
			pj = p.PhoneNumber
		}
		pj = c.norm(pj)
		name := c.DisplayName(pj.String())
		if c.isSelf(pj) {
			name = i18n.T("Você")
		} else if pj.Server == types.HiddenUserServer && p.DisplayName != "" {
			name = p.DisplayName
		}
		out.Participants = append(out.Participants, model.Participant{
			JID: pj.String(), Name: name, Admin: p.IsAdmin || p.IsSuperAdmin,
		})
	}
	sort.SliceStable(out.Participants, func(a, b int) bool {
		pa, pb := out.Participants[a], out.Participants[b]
		if pa.Admin != pb.Admin {
			return pa.Admin
		}
		return strings.ToLower(pa.Name) < strings.ToLower(pb.Name)
	})
	return out, nil
}

func (c *Client) updateGroupName(jid, name string) {
	if name == "" {
		return
	}
	ch, err := c.store.Chat(jid)
	if err != nil || ch == nil || ch.Name == name {
		return
	}
	if c.store.SetChatName(jid, name) == nil {
		c.names.Delete(jid)
		c.emit(evChat(jid))
	}
}

// fetchGroupName busca o assunto de um grupo recém-visto.
func (c *Client) fetchGroupName(j types.JID) {
	cli, err := c.connectedWA()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(c.baseCtx, 30*time.Second)
	defer cancel()
	gi, err := cli.GetGroupInfo(ctx, j)
	if err != nil {
		return
	}
	c.updateGroupName(j.String(), gi.Name)
	c.noteGroupEphemeral(j.String(), gi)
}

// Contacts lista os contatos salvos (e contas comerciais conhecidas), ordenados por nome.
func (c *Client) Contacts() ([]model.Contact, error) {
	cli := c.wa()
	if cli == nil || cli.Store == nil || cli.Store.Contacts == nil || cli.Store.ID == nil {
		return nil, errNotConnected
	}
	all, err := cli.Store.Contacts.GetAllContacts(c.bg())
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(all))
	out := make([]model.Contact, 0, len(all))
	for j, info := range all {
		name := info.FullName
		if name == "" {
			name = info.FirstName
		}
		if name == "" {
			name = info.BusinessName
		}
		if name == "" {
			continue // só push name: não é contato salvo
		}
		pj := c.norm(j)
		if pj.Server != types.DefaultUserServer || seen[pj.User] || c.isSelf(pj) {
			continue
		}
		seen[pj.User] = true
		out = append(out, model.Contact{JID: pj.String(), Name: name, Phone: formatPhone(pj.User)})
	}
	sort.Slice(out, func(a, b int) bool { return strings.ToLower(out[a].Name) < strings.ToLower(out[b].Name) })
	return out, nil
}

// onJoinedGroup cria a conversa do grupo em que entramos, com uma mensagem de sistema (sem ela a
// conversa ficaria no fim da lista, sem prévia nem horário, até chegar a primeira mensagem).
func (c *Client) onJoinedGroup(evt *events.JoinedGroup) {
	jid := evt.JID.String()
	if err := c.store.EnsureChat(jid, evt.GroupName.Name, true); err != nil {
		return
	}
	c.names.Delete(jid)
	var actorJ types.JID
	if evt.SenderPN != nil && !evt.SenderPN.IsEmpty() {
		actorJ = *evt.SenderPN
	} else if evt.Sender != nil {
		actorJ = *evt.Sender
	}
	actorJ = c.norm(actorJ)
	var text string
	switch {
	case evt.Reason == "invite":
		text = "Você entrou usando o link de convite"
	case c.isSelf(actorJ):
		text = fmt.Sprintf("%s criou o grupo “%s”", "Você", evt.GroupName.Name)
	case !actorJ.IsEmpty():
		text = fmt.Sprintf("%s adicionou %s", actor(actorJ, c), "você")
	default:
		text = "Você foi adicionado ao grupo"
	}
	// ID estável: o mesmo aviso repetido (reconexão) não duplica
	key := evt.CreateKey
	if key == "" && !evt.GroupCreated.IsZero() {
		key = fmt.Sprint(evt.GroupCreated.Unix())
	}
	m := &model.Message{
		ChatJID:   jid,
		ID:        "sys-join-" + sanitize(evt.JID.User) + "-" + sanitize(key),
		SenderJID: actorJ.String(),
		FromMe:    c.isSelf(actorJ),
		TS:        time.Now().Unix(),
		Type:      model.TypeSystem,
		Text:      text,
	}
	c.storeNew(m, false, true)
}

// onGroupInfo grava mudanças de grupo como mensagens de sistema e atualiza o assunto.
func (c *Client) onGroupInfo(evt *events.GroupInfo) {
	jid := evt.JID.String()
	if _, err := c.store.Chat(jid); err != nil {
		return
	}
	var actorJ types.JID
	if evt.SenderPN != nil && !evt.SenderPN.IsEmpty() {
		actorJ = *evt.SenderPN
	} else if evt.Sender != nil {
		actorJ = *evt.Sender
	}
	actorJ = c.norm(actorJ)
	who := actor(actorJ, c)
	ts := evt.Timestamp
	if ts.IsZero() {
		ts = time.Now()
	}
	names := func(js []types.JID) string {
		ss := make([]string, len(js))
		for i, j := range js {
			ss[i] = j.String()
		}
		return joinNames(ss, c)
	}
	var texts []string
	if evt.Name != nil {
		c.updateGroupName(jid, evt.Name.Name)
		texts = append(texts, fmt.Sprintf("%s mudou o nome do grupo para “%s”", who, evt.Name.Name))
	}
	if evt.Topic != nil {
		if evt.Topic.TopicDeleted {
			texts = append(texts, fmt.Sprintf("%s apagou a descrição do grupo", who))
		} else {
			texts = append(texts, fmt.Sprintf("%s mudou a descrição do grupo", who))
		}
	}
	if len(evt.Join) > 0 {
		switch {
		case evt.JoinReason == "invite":
			texts = append(texts, fmt.Sprintf("%s entrou usando o link de convite", capitalize(names(evt.Join))))
		case actorJ.IsEmpty() || (len(evt.Join) == 1 && c.norm(evt.Join[0]) == actorJ):
			texts = append(texts, fmt.Sprintf("%s entrou", capitalize(names(evt.Join))))
		default:
			texts = append(texts, fmt.Sprintf("%s adicionou %s", who, names(evt.Join)))
		}
	}
	if len(evt.Leave) > 0 {
		if actorJ.IsEmpty() || (len(evt.Leave) == 1 && c.norm(evt.Leave[0]) == actorJ) {
			texts = append(texts, fmt.Sprintf("%s saiu", capitalize(names(evt.Leave))))
		} else {
			texts = append(texts, fmt.Sprintf("%s removeu %s", who, names(evt.Leave)))
		}
	}
	if len(evt.Promote) > 0 {
		texts = append(texts, fmt.Sprintf("%s tornou %s admin", who, names(evt.Promote)))
	}
	if len(evt.Demote) > 0 {
		texts = append(texts, fmt.Sprintf("%s removeu %s como admin", who, names(evt.Demote)))
	}
	if evt.Ephemeral != nil {
		if evt.Ephemeral.IsEphemeral {
			texts = append(texts, fmt.Sprintf("%s ativou as mensagens temporárias (%s)", who, humanDuration(int64(evt.Ephemeral.DisappearingTimer))))
		} else {
			texts = append(texts, fmt.Sprintf("%s desativou as mensagens temporárias", who))
		}
	}
	if evt.Delete != nil {
		texts = append(texts, "O grupo foi desativado")
	}
	for i, t := range texts {
		m := &model.Message{
			ChatJID:   jid,
			ID:        fmt.Sprintf("sys-%d-%d-%s", ts.UnixNano(), i, sanitize(actorJ.User)),
			SenderJID: actorJ.String(),
			FromMe:    c.isSelf(actorJ),
			TS:        ts.Unix(),
			Type:      model.TypeSystem,
			Text:      t,
		}
		c.storeNew(m, false, true)
	}
}
