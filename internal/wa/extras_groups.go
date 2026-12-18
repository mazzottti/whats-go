package wa

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"

	"whats-go/internal/i18n"
)

const (
	maxGroupName  = 100  // assunto do grupo
	maxGroupTopic = 2048 // descrição
)

// groupJID valida um JID de grupo vindo da UI.
func groupJID(s string) (types.JID, error) {
	j, err := parseJID(s)
	if err != nil {
		return j, err
	}
	if j.Server != types.GroupServer {
		return j, fmt.Errorf(i18n.T("%s não é um grupo"), s)
	}
	return j, nil
}

// participantJIDs converte JIDs ou números em JIDs de usuário, sem repetir e sem a própria conta.
func (c *Client) participantJIDs(list []string) ([]types.JID, error) {
	out := make([]types.JID, 0, len(list))
	seen := map[string]bool{}
	for _, s := range list {
		j, err := c.userJID(s)
		if err != nil {
			return nil, fmt.Errorf(i18n.T("participante %q: %w"), s, err)
		}
		if c.isSelf(j) || seen[j.User] {
			continue
		}
		seen[j.User] = true
		out = append(out, j)
	}
	return out, nil
}

// CreateGroup cria um grupo e a conversa correspondente.
func (c *Client) CreateGroup(ctx context.Context, name string, participants []string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New(i18n.T("informe o nome do grupo"))
	}
	if utf8.RuneCountInString(name) > maxGroupName {
		return "", errors.New(i18n.T("o nome do grupo pode ter no máximo 100 caracteres"))
	}
	ps, err := c.participantJIDs(participants)
	if err != nil {
		return "", err
	}
	cli, err := c.readyWA()
	if err != nil {
		return "", err
	}
	ctx, cancel := c.ctxOp(ctx, 60*time.Second)
	defer cancel()
	gi, err := cli.CreateGroup(ctx, whatsmeow.ReqCreateGroup{Name: name, Participants: ps})
	if err != nil {
		return "", ptErr("criando o grupo", err)
	}
	jid := gi.JID.String()
	if gi.Name != "" {
		name = gi.Name
	}
	if err := c.store.EnsureChat(jid, name, true); err != nil {
		c.log.Warnf("EnsureChat %s: %v", jid, err)
	}
	c.names.Delete(jid)
	c.forgetJoinedGroups()
	c.emit(evChat(jid))
	if failed := failedParticipants(gi.Participants); failed > 0 {
		return jid, fmt.Errorf(i18n.T("grupo criado, mas %d participante(s) não puderam ser adicionados (privacidade deles exige convite)"), failed)
	}
	return jid, nil
}

func failedParticipants(ps []types.GroupParticipant) int {
	n := 0
	for _, p := range ps {
		if p.Error != 0 {
			n++
		}
	}
	return n
}

// LeaveGroup sai do grupo (a conversa continua na lista, como no celular).
func (c *Client) LeaveGroup(ctx context.Context, jid string) error {
	j, err := groupJID(jid)
	if err != nil {
		return err
	}
	cli, err := c.readyWA()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxOp(ctx, 30*time.Second)
	defer cancel()
	if err := cli.LeaveGroup(ctx, j); err != nil {
		return ptErr("saindo do grupo", err)
	}
	c.forgetJoinedGroups()
	c.emit(evChat(j.String()))
	return nil
}

// SetGroupName troca o assunto do grupo.
func (c *Client) SetGroupName(ctx context.Context, jid, name string) error {
	j, err := groupJID(jid)
	if err != nil {
		return err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New(i18n.T("o nome do grupo não pode ficar vazio"))
	}
	if utf8.RuneCountInString(name) > maxGroupName {
		return errors.New(i18n.T("o nome do grupo pode ter no máximo 100 caracteres"))
	}
	cli, err := c.readyWA()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxOp(ctx, 30*time.Second)
	defer cancel()
	if err := cli.SetGroupName(ctx, j, name); err != nil {
		return ptErr("trocando o nome do grupo", err)
	}
	c.updateGroupName(j.String(), name)
	c.forgetJoinedGroups()
	return nil
}

// SetGroupTopic troca a descrição ("" apaga).
func (c *Client) SetGroupTopic(ctx context.Context, jid, topic string) error {
	j, err := groupJID(jid)
	if err != nil {
		return err
	}
	topic = strings.TrimSpace(topic)
	if utf8.RuneCountInString(topic) > maxGroupTopic {
		return errors.New(i18n.T("a descrição pode ter no máximo 2048 caracteres"))
	}
	cli, err := c.readyWA()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxOp(ctx, 30*time.Second)
	defer cancel()
	if err := cli.SetGroupTopic(ctx, j, "", "", topic); err != nil {
		return ptErr("trocando a descrição", err)
	}
	c.emit(evChat(j.String()))
	return nil
}

// SetGroupAvatar troca a foto do grupo ("" remove).
func (c *Client) SetGroupAvatar(ctx context.Context, jid, imagePath string) error {
	j, err := groupJID(jid)
	if err != nil {
		return err
	}
	var data []byte
	if imagePath != "" {
		if data, err = c.avatarJPEG(ctx, imagePath); err != nil {
			return err
		}
	}
	cli, err := c.readyWA()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxOp(ctx, 60*time.Second)
	defer cancel()
	if _, err := cli.SetGroupPhoto(ctx, j, data); err != nil {
		return ptErr("trocando a foto do grupo", err)
	}
	c.dropAvatar(j)
	return nil
}

// UpdateParticipants adiciona, remove, promove ou rebaixa participantes.
func (c *Client) UpdateParticipants(ctx context.Context, jid string, participants []string, action string) error {
	j, err := groupJID(jid)
	if err != nil {
		return err
	}
	var act whatsmeow.ParticipantChange
	verb := ""
	switch action {
	case "add":
		act, verb = whatsmeow.ParticipantChangeAdd, i18n.T("adicionados")
	case "remove":
		act, verb = whatsmeow.ParticipantChangeRemove, i18n.T("removidos")
	case "promote":
		act, verb = whatsmeow.ParticipantChangePromote, i18n.T("promovidos a admin")
	case "demote":
		act, verb = whatsmeow.ParticipantChangeDemote, i18n.T("rebaixados")
	default:
		return fmt.Errorf(i18n.T("ação desconhecida %q (use add, remove, promote ou demote)"), action)
	}
	ps, err := c.participantJIDs(participants)
	if err != nil {
		return err
	}
	if len(ps) == 0 {
		return errors.New(i18n.T("nenhum participante informado"))
	}
	cli, err := c.readyWA()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxOp(ctx, 60*time.Second)
	defer cancel()
	res, err := cli.UpdateGroupParticipants(ctx, j, ps, act)
	if err != nil {
		return ptErr("alterando participantes", err)
	}
	c.forgetJoinedGroups()
	c.emit(evChat(j.String()))
	if n := failedParticipants(res); n > 0 {
		hint := ""
		for _, p := range res {
			if p.Error == 403 && act == whatsmeow.ParticipantChangeAdd {
				hint = i18n.T(" (a privacidade de alguns só permite entrar por convite)")
			}
		}
		return fmt.Errorf(i18n.T("%d de %d participante(s) não puderam ser %s%s"), n, len(ps), verb, hint)
	}
	return nil
}

// GroupInviteLink devolve o link de convite (reset = revoga o anterior e gera outro).
func (c *Client) GroupInviteLink(ctx context.Context, jid string, reset bool) (string, error) {
	j, err := groupJID(jid)
	if err != nil {
		return "", err
	}
	cli, err := c.readyWA()
	if err != nil {
		return "", err
	}
	ctx, cancel := c.ctxOp(ctx, 30*time.Second)
	defer cancel()
	link, err := cli.GetGroupInviteLink(ctx, j, reset)
	if err != nil {
		return "", ptErr("obtendo o link de convite", err)
	}
	return link, nil
}

// inviteCode extrai o código de um link chat.whatsapp.com (ou devolve o próprio código).
func inviteCode(link string) (string, error) {
	s := strings.TrimSpace(link)
	if strings.Contains(s, "/") {
		if !strings.Contains(s, "://") {
			s = "https://" + s
		}
		u, err := url.Parse(s)
		if err != nil || !strings.EqualFold(strings.TrimPrefix(u.Hostname(), "www."), "chat.whatsapp.com") {
			return "", errors.New(i18n.T("link de convite inválido (esperado https://chat.whatsapp.com/...)"))
		}
		s = strings.Trim(u.Path, "/")
		if i := strings.LastIndex(s, "/"); i >= 0 {
			s = s[i+1:]
		}
	}
	if len(s) < 10 || len(s) > 40 {
		return "", errors.New(i18n.T("código de convite inválido"))
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return "", errors.New(i18n.T("código de convite inválido"))
		}
	}
	return s, nil
}

// JoinGroupLink entra num grupo pelo link de convite e devolve o JID.
func (c *Client) JoinGroupLink(ctx context.Context, link string) (string, error) {
	code, err := inviteCode(link)
	if err != nil {
		return "", err
	}
	cli, err := c.readyWA()
	if err != nil {
		return "", err
	}
	ctx, cancel := c.ctxOp(ctx, 60*time.Second)
	defer cancel()
	name := ""
	if gi, err := cli.GetGroupInfoFromLink(ctx, code); err == nil && gi != nil {
		name = gi.Name
	}
	j, err := cli.JoinGroupWithLink(ctx, code)
	if err != nil {
		return "", ptErr("entrando no grupo", err)
	}
	return c.joined(j, name), nil
}

// JoinGroupInvite aceita o convite recebido numa mensagem e devolve o JID do grupo.
func (c *Client) JoinGroupInvite(ctx context.Context, group, inviter, code string, expiration int64) (string, error) {
	j, err := types.ParseJID(group)
	by, err2 := types.ParseJID(inviter)
	if err != nil || err2 != nil || j.Server != types.GroupServer || code == "" {
		return "", errors.New(i18n.T("convite inválido"))
	}
	cli, err := c.readyWA()
	if err != nil {
		return "", err
	}
	ctx, cancel := c.ctxOp(ctx, 60*time.Second)
	defer cancel()
	name := ""
	if gi, err := cli.GetGroupInfoFromInvite(ctx, j, by, code, expiration); err == nil && gi != nil {
		name = gi.Name
	}
	if err := cli.JoinGroupWithInvite(ctx, j, by, code, expiration); err != nil {
		return "", ptErr("entrando no grupo", err)
	}
	return c.joined(j, name), nil
}

// joined registra a conversa do grupo em que a conta acabou de entrar.
func (c *Client) joined(j types.JID, name string) string {
	jid := j.String()
	if err := c.store.EnsureChat(jid, name, true); err != nil {
		c.log.Warnf("EnsureChat %s: %v", jid, err)
	}
	c.names.Delete(jid)
	c.forgetJoinedGroups()
	if name == "" {
		go c.fetchGroupName(j)
	}
	c.emit(evChat(jid))
	return jid
}

// SetGroupSettings: announce = só admins enviam; locked = só admins editam os dados.
func (c *Client) SetGroupSettings(ctx context.Context, jid string, announce, locked *bool) error {
	j, err := groupJID(jid)
	if err != nil {
		return err
	}
	if announce == nil && locked == nil {
		return nil
	}
	cli, err := c.readyWA()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxOp(ctx, 30*time.Second)
	defer cancel()
	if announce != nil {
		if err := cli.SetGroupAnnounce(ctx, j, *announce); err != nil {
			return ptErr("alterando quem pode enviar mensagens", err)
		}
	}
	if locked != nil {
		if err := cli.SetGroupLocked(ctx, j, *locked); err != nil {
			return ptErr("alterando quem pode editar os dados do grupo", err)
		}
	}
	c.emit(evChat(j.String()))
	return nil
}
