package wa

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

const (
	maxPushName = 25  // limite do WhatsApp para o nome de perfil
	maxAbout    = 139 // limite do recado
)

// MyProfile devolve o perfil da conta. Sem conexão, devolve só o que há localmente
// (nome, número, foto em cache), sem erro.
func (c *Client) MyProfile(ctx context.Context) (*model.Profile, error) {
	cli := c.wa()
	if cli == nil || cli.Store == nil || cli.Store.ID == nil {
		return nil, errNotPaired
	}
	self := c.selfJID()
	p := &model.Profile{JID: self.String(), Name: cli.Store.PushName, Phone: formatPhone(self.User)}
	p.Avatar = c.cachedAvatar(self)
	if !cli.IsConnected() {
		return p, nil
	}
	ctx, cancel := c.ctxOp(ctx, 30*time.Second)
	defer cancel()
	if info, err := cli.GetUserInfo(ctx, []types.JID{self}); err == nil {
		if ui, ok := pickUserInfo(info, self); ok {
			p.About = ui.Status
			p.Business = ui.VerifiedName != nil
		}
	} else {
		c.log.Debugf("GetUserInfo próprio: %v", err)
	}
	if path, err := c.Avatar(ctx, self.String()); err == nil {
		p.Avatar = path
	}
	return p, nil
}

// pickUserInfo acha a entrada de j no resultado (a chave pode vir com outro servidor).
func pickUserInfo(m map[types.JID]types.UserInfo, j types.JID) (types.UserInfo, bool) {
	if ui, ok := m[j]; ok {
		return ui, true
	}
	for k, ui := range m {
		if k.User == j.User {
			return ui, true
		}
	}
	if len(m) == 1 {
		for _, ui := range m {
			return ui, true
		}
	}
	return types.UserInfo{}, false
}

// cachedAvatar devolve a foto já em disco (sem rede) ou "".
func (c *Client) cachedAvatar(j types.JID) string {
	key := j.String()
	if ch, err := c.store.Chat(key); err == nil && ch != nil && ch.AvatarPath != "" && fileExists(ch.AvatarPath) {
		return ch.AvatarPath
	}
	if p := c.avatarFile(key); fileExists(p) {
		return p
	}
	return ""
}

func (c *Client) avatarFile(key string) string {
	if c.media != nil {
		return c.media.AvatarPath(key)
	}
	return filepath.Join(c.cfg.DataDir, "avatars", sanitize(key)+".jpg")
}

// dropAvatar esquece a foto em cache de key (arquivo, conversa e cache de "sem foto").
func (c *Client) dropAvatar(j types.JID) {
	os.Remove(c.avatarFile(j.String()))
	c.onPicture(&events.Picture{JID: j})
}

// SetMyName troca o nome de perfil (push name) pelo app state, como o celular faz.
func (c *Client) SetMyName(ctx context.Context, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New(i18n.T("o nome não pode ficar vazio"))
	}
	if utf8.RuneCountInString(name) > maxPushName {
		return errors.New(i18n.T("o nome pode ter no máximo 25 caracteres"))
	}
	cli, err := c.readyWA()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxOp(ctx, 60*time.Second)
	defer cancel()
	if err := cli.SendAppState(ctx, appstate.BuildSettingPushName(name)); err != nil {
		return ptErr("trocando o nome", err)
	}
	// a ressincronização da whatsmeow também grava; garante já e reenvia a presença com o nome novo
	cli.Store.PushName = name
	if err := cli.Store.Save(ctx); err != nil {
		c.log.Warnf("gravando push name: %v", err)
	}
	c.resetPresence()
	return nil
}

// SetMyAbout troca o recado (about).
func (c *Client) SetMyAbout(ctx context.Context, about string) error {
	about = strings.TrimSpace(about)
	if utf8.RuneCountInString(about) > maxAbout {
		return errors.New(i18n.T("o recado pode ter no máximo 139 caracteres"))
	}
	cli, err := c.readyWA()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxOp(ctx, 30*time.Second)
	defer cancel()
	if err := cli.SetStatusMessage(ctx, types.SetStatusInput{Text: &about}); err != nil {
		return ptErr("trocando o recado", err)
	}
	return nil
}

// SetMyAvatar troca a foto de perfil ("" remove). A whatsmeow não tem método próprio para isso:
// SetGroupPhoto monta o IQ w:profile:picture e, com JID vazio, omite o "target" — é o pedido
// que os clientes oficiais usam para a foto da própria conta.
func (c *Client) SetMyAvatar(ctx context.Context, imagePath string) error {
	var data []byte
	if imagePath != "" {
		var err error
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
	if _, err := cli.SetGroupPhoto(ctx, types.EmptyJID, data); err != nil {
		return ptErr("trocando a foto de perfil", err)
	}
	c.dropAvatar(c.selfJID())
	return nil
}

// ContactProfile monta o perfil de um contato (ou grupo). Sem conexão devolve só os dados locais.
func (c *Client) ContactProfile(ctx context.Context, jid string) (*model.Profile, error) {
	cli := c.wa()
	if cli == nil || cli.Store == nil || cli.Store.ID == nil {
		return nil, errNotPaired
	}
	j, err := parseJID(jid)
	if err != nil {
		return nil, err
	}
	j = c.norm(j)
	key := j.String()
	p := &model.Profile{JID: key, Name: c.DisplayName(key), Ephemeral: c.ephemeralSecs(key)}
	if j.Server == types.DefaultUserServer {
		p.Phone = formatPhone(j.User)
	}
	p.Avatar = c.cachedAvatar(j)
	if !cli.IsConnected() {
		return p, nil
	}
	ctx, cancel := c.ctxOp(ctx, 45*time.Second)
	defer cancel()
	if j.Server == types.GroupServer {
		gi, err := cli.GetGroupInfo(ctx, j)
		if err != nil {
			return p, ptErr("consultando o grupo", err)
		}
		c.noteGroupEphemeral(key, gi)
		p.Name, p.About, p.Ephemeral = gi.Name, gi.Topic, c.ephemeralSecs(key)
		if path, err := c.Avatar(ctx, key); err == nil {
			p.Avatar = path
		}
		return p, nil
	}
	if j.Server != types.DefaultUserServer && j.Server != types.HiddenUserServer {
		return p, nil
	}
	if info, err := cli.GetUserInfo(ctx, []types.JID{j}); err == nil {
		if ui, ok := pickUserInfo(info, j); ok {
			p.About = ui.Status
			if ui.VerifiedName != nil {
				p.Business = true
				if p.Name == p.Phone && ui.VerifiedName.Details != nil && ui.VerifiedName.Details.GetVerifiedName() != "" {
					p.Name = ui.VerifiedName.Details.GetVerifiedName()
				}
			}
		}
	} else {
		c.log.Debugf("GetUserInfo %s: %v", key, err)
	}
	if path, err := c.Avatar(ctx, key); err == nil {
		p.Avatar = path
	}
	if bl, err := c.blockSet(ctx, cli); err == nil {
		p.Blocked = bl[j.User]
		if !p.Blocked && cli.Store.LIDs != nil && j.Server == types.DefaultUserServer {
			if lid, err := cli.Store.LIDs.GetLIDForPN(ctx, j); err == nil && !lid.IsEmpty() {
				p.Blocked = bl[lid.User]
			}
		}
	}
	p.Groups = c.commonGroups(ctx, cli, j)
	return p, nil
}

// --- bloqueio ---

const blockTTL = 2 * time.Minute

func (c *Client) forgetBlocklist() {
	c.x.blockMu.Lock()
	c.x.blocked, c.x.blockAt = nil, time.Time{}
	c.x.blockMu.Unlock()
}

// blockSet devolve os usuários bloqueados (chave: parte do usuário, número e LID), com cache curto.
func (c *Client) blockSet(ctx context.Context, cli *whatsmeow.Client) (map[string]bool, error) {
	c.x.blockMu.Lock()
	defer c.x.blockMu.Unlock()
	if c.x.blocked != nil && time.Since(c.x.blockAt) < blockTTL {
		return c.x.blocked, nil
	}
	bl, err := cli.GetBlocklist(ctx, "")
	if err != nil {
		return nil, err
	}
	m := make(map[string]bool)
	if bl != nil {
		for _, it := range bl.Items {
			if !it.LID.IsEmpty() {
				m[it.LID.User] = true
			}
			if !it.PN.IsEmpty() {
				m[it.PN.User] = true
			}
		}
	}
	c.x.blocked, c.x.blockAt = m, time.Now()
	return m, nil
}

// Block bloqueia ou desbloqueia um contato.
func (c *Client) Block(ctx context.Context, jid string, blocked bool) error {
	j, err := c.userJID(jid)
	if err != nil {
		return err
	}
	cli, err := c.readyWA()
	if err != nil {
		return err
	}
	if c.isSelf(j) {
		return errors.New(i18n.T("não é possível bloquear a própria conta"))
	}
	action := events.BlocklistChangeActionUnblock
	if blocked {
		action = events.BlocklistChangeActionBlock
	}
	ctx, cancel := c.ctxOp(ctx, 30*time.Second)
	defer cancel()
	if _, err := cli.UpdateBlocklist(ctx, j, action, ""); err != nil {
		if blocked {
			return ptErr("bloqueando", err)
		}
		return ptErr("desbloqueando", err)
	}
	c.forgetBlocklist()
	c.emit(evChat(j.String()))
	return nil
}

// Blocked lista os contatos bloqueados.
func (c *Client) Blocked(ctx context.Context) ([]model.Contact, error) {
	cli, err := c.readyWA()
	if err != nil {
		return nil, err
	}
	ctx, cancel := c.ctxOp(ctx, 30*time.Second)
	defer cancel()
	bl, err := cli.GetBlocklist(ctx, "")
	if err != nil {
		return nil, ptErr("lendo a lista de bloqueados", err)
	}
	var out []model.Contact
	if bl == nil {
		return out, nil
	}
	seen := map[string]bool{}
	for _, it := range bl.Items {
		j := it.PN
		if j.IsEmpty() {
			j = c.norm(it.LID)
		}
		if j.IsEmpty() || seen[j.String()] {
			continue
		}
		seen[j.String()] = true
		ct := model.Contact{JID: j.String(), Name: c.DisplayName(j.String())}
		if j.Server == types.DefaultUserServer {
			ct.Phone = formatPhone(j.User)
		}
		out = append(out, ct)
	}
	sort.Slice(out, func(a, b int) bool { return strings.ToLower(out[a].Name) < strings.ToLower(out[b].Name) })
	return out, nil
}

// --- grupos em comum ---

const (
	joinedTTL       = 3 * time.Minute
	joinedMaxGroups = 512
	joinedMaxUsers  = 40000 // teto de participantes guardados somando todos os grupos
)

type joinedGroup struct {
	jid, name string
	users     []string // parte do usuário (número e LID) de cada participante, ordenada
}

type joinedCache struct {
	at     time.Time
	groups []joinedGroup
}

func (c *Client) forgetJoinedGroups() {
	c.x.groupsMu.Lock()
	c.x.groups = nil
	c.x.groupsMu.Unlock()
}

// joinedGroups devolve os grupos da conta com participantes (cache curto e limitado).
func (c *Client) joinedGroups(ctx context.Context, cli *whatsmeow.Client) ([]joinedGroup, error) {
	c.x.groupsMu.Lock()
	defer c.x.groupsMu.Unlock()
	if g := c.x.groups; g != nil && time.Since(g.at) < joinedTTL {
		return g.groups, nil
	}
	list, err := cli.GetJoinedGroups(ctx)
	if err != nil {
		return nil, err
	}
	total := 0
	out := make([]joinedGroup, 0, min(len(list), joinedMaxGroups))
	for _, gi := range list {
		if gi == nil || len(out) >= joinedMaxGroups {
			break
		}
		jg := joinedGroup{jid: gi.JID.String(), name: gi.Name}
		if total+2*len(gi.Participants) <= joinedMaxUsers {
			for _, p := range gi.Participants {
				for _, pj := range []types.JID{p.JID, p.PhoneNumber, p.LID} {
					if !pj.IsEmpty() {
						jg.users = append(jg.users, pj.User)
					}
				}
			}
			sort.Strings(jg.users)
			total += len(jg.users)
		}
		c.noteGroupEphemeral(jg.jid, gi)
		out = append(out, jg)
	}
	c.x.groups = &joinedCache{at: time.Now(), groups: out}
	return out, nil
}

// commonGroups lista os grupos em que j também está (vazio em caso de erro).
func (c *Client) commonGroups(ctx context.Context, cli *whatsmeow.Client, j types.JID) []model.Chat {
	gs, err := c.joinedGroups(ctx, cli)
	if err != nil {
		c.log.Debugf("GetJoinedGroups: %v", err)
		return nil
	}
	users := []string{j.User}
	if j.Server == types.DefaultUserServer && cli.Store.LIDs != nil {
		if lid, err := cli.Store.LIDs.GetLIDForPN(ctx, j); err == nil && !lid.IsEmpty() {
			users = append(users, lid.User)
		}
	}
	var out []model.Chat
	for _, g := range gs {
		found := false
		for _, u := range users {
			if i := sort.SearchStrings(g.users, u); i < len(g.users) && g.users[i] == u {
				found = true
				break
			}
		}
		if !found {
			continue
		}
		if ch, err := c.store.Chat(g.jid); err == nil && ch != nil {
			out = append(out, *ch)
		} else {
			out = append(out, model.Chat{JID: g.jid, Name: g.name, IsGroup: true})
		}
	}
	sort.Slice(out, func(a, b int) bool { return strings.ToLower(out[a].Name) < strings.ToLower(out[b].Name) })
	return out
}
