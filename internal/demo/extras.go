package demo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"math/rand"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"whats-go/internal/model"
)

// Recursos extras (model.Extras) com dados fictícios em memória: perfil, bloqueios,
// grupos editáveis, mensagens temporárias, status, privacidade e pareamento por código.
// Cada chamada tem um pequeno atraso simulado e aceita erro injetado (FailNext) com o
// nome da operação indicado em cada método.

type groupState struct {
	name, topic      string
	members          []model.Participant // inclui "Você" enquanto não sai
	announce, locked bool
	invite           string
	left             bool
}

type extrasState struct {
	name, about, avatar string
	blocked             map[string]bool
	groups              map[string]*groupState
	ephem               map[string]int
	privacy             model.Privacy
	status              map[string][]model.StatusItem
	nGroups, nStatus    int
	statusDir           string
}

// recados fictícios dos contatos (por índice em people)
var abouts = []string{
	"Família em primeiro lugar ❤️", "Disponível", "Ocupado", "No trabalho", "Só emergências 📵",
	"Hey there! I am using WhatsApp.", "Vivendo um dia de cada vez", "Em reunião", "🏃‍♀️",
}

// cores de fundo de status de texto (as mesmas que o WhatsApp sorteia)
var statusBGs = []string{"#7acba5", "#6e257e", "#5696ff", "#c1a03f", "#ff8a8c", "#243640", "#8294ca"}

func (b *Backend) initExtras() {
	x := &extrasState{
		name: "Usuário Demo", about: "Disponível",
		blocked: map[string]bool{people[21].jid: true}, // Oficina do Zé
		groups:  map[string]*groupState{},
		ephem:   map[string]int{people[3].jid: 86400}, // Rafael: 24 horas
		privacy: model.Privacy{LastSeen: "contacts", Online: "all", ProfilePhoto: "all", About: "contacts",
			ReadReceipts: "all", GroupAdd: "contact_blacklist", CallAdd: "all"},
		status:    map[string][]model.StatusItem{},
		statusDir: filepath.Join(b.mediaDir, "status"),
	}
	for _, g := range groups {
		gs := &groupState{name: g.name, topic: g.topic}
		gs.members = append(gs.members, model.Participant{JID: selfJID, Name: "Você", Admin: true})
		for i, idx := range g.members {
			p := people[idx]
			gs.members = append(gs.members, model.Participant{JID: p.jid, Name: p.name, Admin: i == 0})
		}
		x.groups[g.jid] = gs
	}
	x.ephem[groups[1].jid] = 604800 // Equipe Dev: 7 dias
	b.x = x
	b.seedStatus()
}

// seedStatus cria 5 feeds de contatos (texto, imagem, vídeo) e o "meu status".
func (b *Backend) seedStatus() {
	now := time.Now().Unix()
	x := b.x
	add := func(sender string, ago int64, t model.MsgType, text string, seen bool, bg string) {
		x.nStatus++
		it := model.StatusItem{ID: fmt.Sprintf("3EB0STATUS%06d", x.nStatus), SenderJID: sender, TS: now - ago,
			Type: t, Text: text, Seen: seen}
		switch t {
		case model.TypeText:
			it.Extra = fmt.Sprintf(`{"bg":%q,"font":0}`, bg)
		case model.TypeImage:
			it.Thumb = sceneThumb(1080, 1350, int64(x.nStatus)*977)
		case model.TypeVideo:
			it.Thumb = sceneThumb(720, 1280, int64(x.nStatus)*977)
		}
		x.status[sender] = append(x.status[sender], it)
	}
	mae, carla, joao, rafael, ana := people[0].jid, people[1].jid, people[2].jid, people[3].jid, people[6].jid
	add(mae, 5*3600, model.TypeText, "Bom dia, família! Que Deus abençoe o dia de vocês ☀️🙏", false, "#c1a03f")
	add(mae, 3*3600, model.TypeImage, "As flores do quintal estão lindas 🌸", false, "")
	add(carla, 2*3600, model.TypeImage, "", false, "")
	add(carla, 40*60, model.TypeVideo, "Show de ontem 🎶", false, "")
	add(joao, 7*3600, model.TypeVideo, "", false, "")
	add(rafael, 9*3600, model.TypeText, "Partiu praia 🏖️", true, "#5696ff")
	add(ana, 12*3600, model.TypeImage, "Fim de semana na serra", true, "")
	add(ana, 11*3600, model.TypeText, "Saudade desse lugar", true, "#6e257e")
	add(selfJID, 4*3600, model.TypeText, "Testando o Whats-Go no Linux 🐧", true, "#243640")
}

// delay simula a latência de rede (cancelável).
func (b *Backend) delay(ctx context.Context, ms int) error {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Duration(ms) * time.Millisecond):
		return nil
	}
}

// begin registra a chamada, aplica o erro injetado e o atraso.
func (b *Backend) begin(ctx context.Context, op string, ms int) error {
	if err := b.enter(op); err != nil {
		b.leave(op)
		return err
	}
	defer b.leave(op)
	return b.delay(ctx, ms)
}

// system grava um aviso de sistema na conversa (como o servidor faria).
func (b *Backend) system(chat, text string) {
	m := &model.Message{ChatJID: chat, ID: b.newID(), SenderJID: selfJID, SenderName: "Você", FromMe: true,
		TS: time.Now().Unix(), Type: model.TypeSystem, Text: text, Status: model.StatusRead}
	if ins, err := b.st.PutMessage(m, true, false); err == nil && ins {
		b.emit(model.EvMessageNew{ChatJID: chat, ID: m.ID})
	}
	b.emit(model.EvChat{JID: chat})
}

func digits(s string) string {
	var sb strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// normPhone valida como o backend real: só dígitos e separadores; DDD obrigatório.
func normPhone(phone string) (string, error) {
	phone = strings.TrimSpace(phone)
	if phone == "" {
		return "", errors.New("informe um número de telefone")
	}
	for _, r := range phone {
		if !(r >= '0' && r <= '9' || strings.ContainsRune(" ()-+.", r)) {
			return "", errors.New("número de telefone inválido: use só dígitos, espaços, parênteses, hífen e +")
		}
	}
	d := digits(phone)
	switch {
	case len(d) == 10 || len(d) == 11:
		d = "55" + d
	case len(d) < 10:
		return "", errors.New("informe o DDD junto com o número")
	case len(d) > 15:
		return "", errors.New("número de telefone inválido")
	}
	return d, nil
}

func personByJID(jid string) (int, bool) {
	for i, p := range people {
		if p.jid == jid {
			return i, true
		}
	}
	return -1, false
}

// --- perfil próprio --------------------------------------------------------------

func (b *Backend) MyProfile(ctx context.Context) (*model.Profile, error) {
	if err := b.begin(ctx, "profile", 150); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return &model.Profile{JID: selfJID, Name: b.x.name, About: b.x.about, Phone: "+55 11 99999-0000",
		Avatar: b.x.avatar}, nil
}

func (b *Backend) SetMyName(ctx context.Context, name string) error {
	if err := b.begin(ctx, "setname", 250); err != nil {
		return err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("o nome não pode ficar vazio")
	}
	if utf8.RuneCountInString(name) > 25 {
		return errors.New("o nome pode ter no máximo 25 caracteres")
	}
	b.mu.Lock()
	b.x.name = name
	b.mu.Unlock()
	return nil
}

func (b *Backend) SetMyAbout(ctx context.Context, about string) error {
	if err := b.begin(ctx, "setabout", 250); err != nil {
		return err
	}
	about = strings.TrimSpace(about)
	if utf8.RuneCountInString(about) > 139 {
		return errors.New("o recado pode ter no máximo 139 caracteres")
	}
	b.mu.Lock()
	b.x.about = about
	b.mu.Unlock()
	return nil
}

// copyAvatar copia a imagem escolhida para o diretório do demo (nome novo a cada troca).
func (b *Backend) copyAvatar(src, key string) (string, error) {
	data, err := os.ReadFile(src)
	if err != nil {
		return "", fmt.Errorf("imagem não encontrada: %w", err)
	}
	if _, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil {
		return "", errors.New("formato de imagem não suportado (use JPEG ou PNG)")
	}
	dir := filepath.Join(b.mediaDir, "avatars")
	_ = os.MkdirAll(dir, 0o755)
	dst := filepath.Join(dir, fmt.Sprintf("%s-%d%s", key, time.Now().UnixNano(), strings.ToLower(filepath.Ext(src))))
	return dst, os.WriteFile(dst, data, 0o644)
}

func (b *Backend) SetMyAvatar(ctx context.Context, imagePath string) error {
	if err := b.begin(ctx, "setavatar", 300); err != nil {
		return err
	}
	path := ""
	if imagePath != "" {
		p, err := b.copyAvatar(imagePath, "self")
		if err != nil {
			return err
		}
		path = p
	}
	b.mu.Lock()
	b.x.avatar = path
	b.avatars[selfJID] = path
	b.mu.Unlock()
	return nil
}

// --- contatos --------------------------------------------------------------------

func (b *Backend) ContactProfile(ctx context.Context, jid string) (*model.Profile, error) {
	if err := b.begin(ctx, "contactprofile", 200); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	p := &model.Profile{JID: jid, Avatar: b.avatars[jid], Ephemeral: b.x.ephem[jid]}
	if g := b.x.groups[jid]; g != nil {
		p.Name, p.About = g.name, g.topic
		return p, nil
	}
	if strings.HasSuffix(jid, "@g.us") {
		return nil, errors.New("grupo não encontrado")
	}
	p.Name = b.names[jid]
	if i, ok := personByJID(jid); ok {
		p.Phone = people[i].phone
		p.About = abouts[i%len(abouts)]
		p.Business = i == 21 // Oficina do Zé
	} else if i := strings.IndexByte(jid, '@'); i > 0 {
		p.Phone = "+" + jid[:i]
		p.About = "Disponível"
	}
	if p.Name == "" {
		p.Name = p.Phone
	}
	p.Blocked = b.x.blocked[jid]
	for gj, g := range b.x.groups {
		if g.left {
			continue
		}
		for _, m := range g.members {
			if m.JID == jid {
				p.Groups = append(p.Groups, model.Chat{JID: gj, Name: g.name, IsGroup: true, AvatarPath: b.avatars[gj]})
				break
			}
		}
	}
	sort.Slice(p.Groups, func(i, j int) bool { return p.Groups[i].Name < p.Groups[j].Name })
	return p, nil
}

func (b *Backend) Block(ctx context.Context, jid string, blocked bool) error {
	if err := b.begin(ctx, "block", 250); err != nil {
		return err
	}
	if jid == selfJID {
		return errors.New("não é possível bloquear a própria conta")
	}
	b.mu.Lock()
	if blocked {
		b.x.blocked[jid] = true
	} else {
		delete(b.x.blocked, jid)
	}
	b.mu.Unlock()
	b.emit(model.EvChat{JID: jid})
	return nil
}

func (b *Backend) Blocked(ctx context.Context) ([]model.Contact, error) {
	if err := b.begin(ctx, "blocked", 150); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []model.Contact
	for jid := range b.x.blocked {
		c := model.Contact{JID: jid, Name: b.names[jid]}
		if i, ok := personByJID(jid); ok {
			c.Phone = people[i].phone
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// CheckPhone: contatos do demo têm WhatsApp; outros números têm se terminarem em dígito par.
func (b *Backend) CheckPhone(ctx context.Context, phone string) (string, bool, error) {
	if err := b.begin(ctx, "checkphone", 300); err != nil {
		return "", false, err
	}
	d, err := normPhone(phone)
	if err != nil {
		return "", false, err
	}
	for _, p := range people {
		if digits(p.phone) == d {
			return p.jid, true, nil
		}
	}
	if (d[len(d)-1]-'0')%2 == 0 {
		return d + "@s.whatsapp.net", true, nil
	}
	return "", false, nil
}

// --- grupos ----------------------------------------------------------------------

func (b *Backend) group(jid string) (*groupState, error) {
	g := b.x.groups[jid]
	if g == nil {
		return nil, fmt.Errorf("%s não é um grupo", jid)
	}
	return g, nil
}

// isAdmin: com b.mu travado.
func (g *groupState) isAdmin(jid string) bool {
	for _, m := range g.members {
		if m.JID == jid {
			return m.Admin
		}
	}
	return false
}

func (b *Backend) CreateGroup(ctx context.Context, name string, participants []string) (string, error) {
	if err := b.begin(ctx, "creategroup", 400); err != nil {
		return "", err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("informe o nome do grupo")
	}
	if utf8.RuneCountInString(name) > 100 {
		return "", errors.New("o nome do grupo pode ter no máximo 100 caracteres")
	}
	b.mu.Lock()
	b.x.nGroups++
	jid := fmt.Sprintf("120363999%09d@g.us", b.x.nGroups)
	g := &groupState{name: name}
	g.members = append(g.members, model.Participant{JID: selfJID, Name: "Você", Admin: true})
	for _, p := range participants {
		if p != selfJID {
			g.members = append(g.members, model.Participant{JID: p, Name: b.names[p]})
		}
	}
	b.x.groups[jid] = g
	b.names[jid] = name
	b.mu.Unlock()
	if err := b.st.EnsureChat(jid, name, true); err != nil {
		return "", err
	}
	b.system(jid, "Você criou o grupo “"+name+"”")
	return jid, nil
}

func (b *Backend) LeaveGroup(ctx context.Context, jid string) error {
	if err := b.begin(ctx, "leave", 300); err != nil {
		return err
	}
	b.mu.Lock()
	g, err := b.group(jid)
	if err == nil {
		g.left = true
		ms := g.members[:0]
		for _, m := range g.members {
			if m.JID != selfJID {
				ms = append(ms, m)
			}
		}
		g.members = ms
	}
	b.mu.Unlock()
	if err != nil {
		return err
	}
	b.system(jid, "Você saiu do grupo")
	return nil
}

// adminOp confere grupo e permissão (só admins editam, como no WhatsApp com "locked").
func (b *Backend) adminOp(jid string, needAdmin bool, fn func(g *groupState) error) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	g, err := b.group(jid)
	if err != nil {
		return err
	}
	if g.left {
		return errors.New("você não participa mais deste grupo")
	}
	if needAdmin && !g.isAdmin(selfJID) {
		return errors.New("apenas admins podem fazer isso")
	}
	return fn(g)
}

func (b *Backend) SetGroupName(ctx context.Context, jid, name string) error {
	if err := b.begin(ctx, "groupname", 300); err != nil {
		return err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("o nome do grupo não pode ficar vazio")
	}
	if utf8.RuneCountInString(name) > 100 {
		return errors.New("o nome do grupo pode ter no máximo 100 caracteres")
	}
	err := b.adminOp(jid, false, func(g *groupState) error {
		if g.locked && !g.isAdmin(selfJID) {
			return errors.New("apenas admins podem editar os dados do grupo")
		}
		g.name = name
		b.names[jid] = name
		return nil
	})
	if err != nil {
		return err
	}
	_ = b.st.SetChatName(jid, name)
	b.system(jid, "Você mudou o nome do grupo para “"+name+"”")
	return nil
}

func (b *Backend) SetGroupTopic(ctx context.Context, jid, topic string) error {
	if err := b.begin(ctx, "grouptopic", 300); err != nil {
		return err
	}
	topic = strings.TrimSpace(topic)
	if utf8.RuneCountInString(topic) > 2048 {
		return errors.New("a descrição pode ter no máximo 2048 caracteres")
	}
	err := b.adminOp(jid, false, func(g *groupState) error {
		if g.locked && !g.isAdmin(selfJID) {
			return errors.New("apenas admins podem editar os dados do grupo")
		}
		g.topic = topic
		return nil
	})
	if err != nil {
		return err
	}
	b.system(jid, "Você mudou a descrição do grupo")
	return nil
}

func (b *Backend) SetGroupAvatar(ctx context.Context, jid, imagePath string) error {
	if err := b.begin(ctx, "groupavatar", 300); err != nil {
		return err
	}
	path := ""
	if imagePath != "" {
		p, err := b.copyAvatar(imagePath, "grupo")
		if err != nil {
			return err
		}
		path = p
	}
	if err := b.adminOp(jid, false, func(*groupState) error { b.avatars[jid] = path; return nil }); err != nil {
		return err
	}
	_ = b.st.SetChatAvatar(jid, path)
	b.system(jid, "Você mudou a imagem deste grupo")
	return nil
}

func (b *Backend) UpdateParticipants(ctx context.Context, jid string, participants []string, action string) error {
	if err := b.begin(ctx, "participants", 350); err != nil {
		return err
	}
	if len(participants) == 0 {
		return errors.New("nenhum participante informado")
	}
	var notes []string
	err := b.adminOp(jid, true, func(g *groupState) error {
		idx := func(j string) int {
			for i, m := range g.members {
				if m.JID == j {
					return i
				}
			}
			return -1
		}
		for _, p := range participants {
			name := b.names[p]
			if name == "" {
				name = "+" + strings.TrimSuffix(p, "@s.whatsapp.net")
			}
			i := idx(p)
			switch action {
			case "add":
				if i < 0 {
					g.members = append(g.members, model.Participant{JID: p, Name: b.names[p]})
					notes = append(notes, "Você adicionou "+name)
				}
			case "remove":
				if i >= 0 {
					g.members = append(g.members[:i], g.members[i+1:]...)
					notes = append(notes, "Você removeu "+name)
				}
			case "promote":
				if i >= 0 {
					g.members[i].Admin = true
				}
			case "demote":
				if i >= 0 {
					g.members[i].Admin = false
				}
			default:
				return fmt.Errorf("ação desconhecida %q (use add, remove, promote ou demote)", action)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, n := range notes {
		b.system(jid, n)
	}
	b.emit(model.EvChat{JID: jid})
	return nil
}

const inviteAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"

func (b *Backend) GroupInviteLink(ctx context.Context, jid string, reset bool) (string, error) {
	if err := b.begin(ctx, "invite", 250); err != nil {
		return "", err
	}
	var code string
	err := b.adminOp(jid, true, func(g *groupState) error {
		if g.invite == "" || reset {
			var sb strings.Builder
			for i := 0; i < 22; i++ {
				sb.WriteByte(inviteAlphabet[b.r.Intn(len(inviteAlphabet))])
			}
			g.invite = sb.String()
		}
		code = g.invite
		return nil
	})
	if err != nil {
		return "", err
	}
	return "https://chat.whatsapp.com/" + code, nil
}

func inviteCode(link string) (string, error) {
	s := strings.TrimSpace(link)
	if strings.Contains(s, "/") {
		if !strings.Contains(s, "://") {
			s = "https://" + s
		}
		u, err := url.Parse(s)
		if err != nil || !strings.EqualFold(strings.TrimPrefix(u.Hostname(), "www."), "chat.whatsapp.com") {
			return "", errors.New("link de convite inválido (esperado https://chat.whatsapp.com/...)")
		}
		s = strings.Trim(u.Path, "/")
	}
	if len(s) < 10 || len(s) > 40 {
		return "", errors.New("código de convite inválido")
	}
	return s, nil
}

// JoinGroupInvite: o convite por mensagem segue a mesma regra do link.
func (b *Backend) JoinGroupInvite(ctx context.Context, group, inviter, code string, expiration int64) (string, error) {
	return b.JoinGroupLink(ctx, code)
}

// JoinGroupLink: um convite conhecido volta ao grupo; qualquer outro código válido cria
// um grupo fictício "Clube do Livro".
func (b *Backend) JoinGroupLink(ctx context.Context, link string) (string, error) {
	if err := b.begin(ctx, "join", 400); err != nil {
		return "", err
	}
	code, err := inviteCode(link)
	if err != nil {
		return "", err
	}
	b.mu.Lock()
	jid := ""
	for gj, g := range b.x.groups {
		if g.invite == code {
			jid = gj
			break
		}
	}
	if jid == "" {
		b.x.nGroups++
		jid = fmt.Sprintf("120363888%09d@g.us", b.x.nGroups)
		g := &groupState{name: "Clube do Livro 📚", topic: "Um livro por mês", invite: code}
		for i, idx := range []int{9, 16, 19} {
			p := people[idx]
			g.members = append(g.members, model.Participant{JID: p.jid, Name: p.name, Admin: i == 0})
		}
		b.x.groups[jid] = g
		b.names[jid] = g.name
	}
	g := b.x.groups[jid]
	for _, m := range g.members {
		if m.JID == selfJID { // já participa
			b.mu.Unlock()
			return jid, nil
		}
	}
	g.left = false
	g.members = append(g.members, model.Participant{JID: selfJID, Name: "Você"})
	name := g.name
	b.mu.Unlock()
	if err := b.st.EnsureChat(jid, name, true); err != nil {
		return "", err
	}
	b.system(jid, "Você entrou usando o link de convite deste grupo")
	return jid, nil
}

func (b *Backend) SetGroupSettings(ctx context.Context, jid string, announce, locked *bool) error {
	if err := b.begin(ctx, "groupsettings", 250); err != nil {
		return err
	}
	return b.adminOp(jid, true, func(g *groupState) error {
		if announce != nil {
			g.announce = *announce
		}
		if locked != nil {
			g.locked = *locked
		}
		return nil
	})
}

// GroupSettings (só do demo, para o autoteste) devolve announce e locked.
func (b *Backend) GroupSettings(jid string) (announce, locked bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if g := b.x.groups[jid]; g != nil {
		return g.announce, g.locked
	}
	return false, false
}

// --- conversa --------------------------------------------------------------------

func ephemText(secs int) string {
	switch secs {
	case 86400:
		return "24 horas"
	case 604800:
		return "7 dias"
	case 7776000:
		return "90 dias"
	}
	return ""
}

func (b *Backend) SetEphemeral(ctx context.Context, chatJID string, seconds int) error {
	if err := b.begin(ctx, "ephemeral", 250); err != nil {
		return err
	}
	if seconds != 0 && ephemText(seconds) == "" {
		return errors.New("duração inválida: use 0, 24 horas, 7 dias ou 90 dias")
	}
	b.mu.Lock()
	if seconds == 0 {
		delete(b.x.ephem, chatJID)
	} else {
		b.x.ephem[chatJID] = seconds
	}
	b.mu.Unlock()
	text := "Você desativou as mensagens temporárias"
	if seconds > 0 {
		text = "Você ativou as mensagens temporárias (" + ephemText(seconds) + ")"
	}
	b.system(chatJID, text)
	return nil
}

func (b *Backend) ClearChat(ctx context.Context, chatJID string) error {
	if err := b.begin(ctx, "clear", 250); err != nil {
		return err
	}
	if err := b.st.ClearChat(chatJID); err != nil {
		return err
	}
	b.emit(model.EvChat{JID: chatJID})
	return nil
}

// --- status ----------------------------------------------------------------------

func (b *Backend) StatusFeeds() ([]model.StatusFeed, error) {
	if err := b.check("statusfeeds"); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	limit := time.Now().Add(-24 * time.Hour).Unix()
	var out []model.StatusFeed
	for sender, items := range b.x.status {
		f := model.StatusFeed{SenderJID: sender, Name: b.names[sender]}
		if sender == selfJID {
			f.Name = "Meu status"
		}
		for _, it := range items {
			if it.TS >= limit {
				f.Items = append(f.Items, it)
			}
		}
		if len(f.Items) > 0 {
			sort.Slice(f.Items, func(i, j int) bool { return f.Items[i].TS < f.Items[j].TS })
			out = append(out, f)
		}
	}
	unseen := func(f *model.StatusFeed) bool {
		for _, it := range f.Items {
			if !it.Seen {
				return true
			}
		}
		return false
	}
	sort.SliceStable(out, func(i, j int) bool {
		fa, fb := &out[i], &out[j]
		if (fa.SenderJID == selfJID) != (fb.SenderJID == selfJID) {
			return fa.SenderJID == selfJID
		}
		if ua, ub := unseen(fa), unseen(fb); ua != ub {
			return ua
		}
		return fa.Items[len(fa.Items)-1].TS > fb.Items[len(fb.Items)-1].TS
	})
	return out, nil
}

// statusItem devolve o ponteiro do item (com b.mu travado).
func (b *Backend) statusItem(sender, id string) *model.StatusItem {
	for i := range b.x.status[sender] {
		if b.x.status[sender][i].ID == id {
			return &b.x.status[sender][i]
		}
	}
	return nil
}

var errStatusNotFound = errors.New("status não encontrado (pode ter expirado)")

func (b *Backend) DownloadStatus(ctx context.Context, senderJID, id string) (string, error) {
	if err := b.begin(ctx, "statusdl", 500); err != nil {
		return "", err
	}
	b.mu.Lock()
	it := b.statusItem(senderJID, id)
	var cp model.StatusItem
	if it != nil {
		cp = *it
	}
	b.mu.Unlock()
	if it == nil {
		return "", errStatusNotFound
	}
	if cp.MediaPath != "" && fileExists(cp.MediaPath) {
		return cp.MediaPath, nil
	}
	seed := int64(len(id)) * int64(id[len(id)-1])
	var data []byte
	ext := ""
	switch cp.Type {
	case model.TypeImage:
		data, ext = encJPEG(scene(1080, 1350, seed, 0), 82), ".jpg"
	case model.TypeVideo:
		data, ext = animatedGIF(360, 640, seed, 10), ".gif"
	default:
		return "", errors.New("este status não tem mídia para baixar")
	}
	_ = os.MkdirAll(b.x.statusDir, 0o755)
	path := filepath.Join(b.x.statusDir, id+ext)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	b.mu.Lock()
	if it := b.statusItem(senderJID, id); it != nil {
		it.MediaPath = path
	}
	b.mu.Unlock()
	b.emit(model.EvStatus{SenderJID: senderJID})
	return path, nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func (b *Backend) MarkStatusSeen(ctx context.Context, senderJID, id string) error {
	if err := b.begin(ctx, "statusseen", 80); err != nil {
		return err
	}
	b.mu.Lock()
	it := b.statusItem(senderJID, id)
	changed := it != nil && !it.Seen
	if changed {
		it.Seen = true
	}
	b.mu.Unlock()
	if it == nil {
		return errStatusNotFound
	}
	if changed {
		b.emit(model.EvStatus{SenderJID: senderJID})
	}
	return nil
}

func (b *Backend) addOwnStatus(it model.StatusItem) {
	b.mu.Lock()
	b.x.nStatus++
	it.ID = fmt.Sprintf("3EB0MYSTATUS%06d", b.x.nStatus)
	it.SenderJID, it.TS, it.Seen = selfJID, time.Now().Unix(), true
	b.x.status[selfJID] = append(b.x.status[selfJID], it)
	b.mu.Unlock()
	b.emit(model.EvStatus{SenderJID: selfJID})
}

func (b *Backend) PostTextStatus(ctx context.Context, text string) error {
	return b.PostTextStatusBG(ctx, text, "")
}

// PostTextStatusBG publica com a cor de fundo escolhida ("" = sorteada). Opcional: a UI
// usa quando o backend oferece; o real sorteia a cor.
func (b *Backend) PostTextStatusBG(ctx context.Context, text, bg string) error {
	if err := b.begin(ctx, "statuspost", 500); err != nil {
		return err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("o status não pode ficar vazio")
	}
	if utf8.RuneCountInString(text) > 700 {
		return errors.New("o status de texto pode ter no máximo 700 caracteres")
	}
	if bg == "" {
		bg = statusBGs[rand.Intn(len(statusBGs))]
	}
	b.addOwnStatus(model.StatusItem{Type: model.TypeText, Text: text, Extra: fmt.Sprintf(`{"bg":%q,"font":0}`, bg)})
	return nil
}

func (b *Backend) PostMediaStatus(ctx context.Context, path string, kind model.MsgType, caption string) error {
	if err := b.begin(ctx, "statuspost", 700); err != nil {
		return err
	}
	switch kind {
	case model.TypeImage, model.TypeVideo, model.TypeGIF, model.TypeVoice:
	default:
		return fmt.Errorf("tipo de status não suportado: %s (use imagem, vídeo ou voz)", kind)
	}
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("arquivo não encontrado: %w", err)
	}
	if utf8.RuneCountInString(caption) > 700 {
		return errors.New("a legenda pode ter no máximo 700 caracteres")
	}
	if kind == model.TypeGIF {
		kind = model.TypeVideo
	}
	it := model.StatusItem{Type: kind, Text: caption, MediaPath: path}
	if kind == model.TypeImage {
		if f, err := os.Open(path); err == nil {
			if img, _, err := image.Decode(f); err == nil {
				it.Thumb, _, _ = thumbFromImage(img)
			}
			f.Close()
		}
	} else {
		it.Thumb = sceneThumb(720, 1280, time.Now().UnixNano())
	}
	b.addOwnStatus(it)
	return nil
}

// --- privacidade e conta ---------------------------------------------------------

var privacyAllowed = map[string][]model.PrivacyValue{
	"last":         {"all", "contacts", "contact_blacklist", "none"},
	"status":       {"all", "contacts", "contact_blacklist", "none"},
	"profile":      {"all", "contacts", "contact_blacklist", "none"},
	"groupadd":     {"all", "contacts", "contact_blacklist", "none"},
	"readreceipts": {"all", "none"},
	"online":       {"all", "match_last_seen"},
	"calladd":      {"all", "known"},
}

func (b *Backend) GetPrivacy(ctx context.Context) (*model.Privacy, error) {
	if err := b.begin(ctx, "privacy", 300); err != nil {
		return nil, err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.x.privacy
	return &p, nil
}

func (b *Backend) SetPrivacy(ctx context.Context, field string, value model.PrivacyValue) error {
	if err := b.begin(ctx, "setprivacy", 250); err != nil {
		return err
	}
	allowed, ok := privacyAllowed[field]
	if !ok {
		return fmt.Errorf("campo de privacidade desconhecido: %q", field)
	}
	valid := false
	for _, a := range allowed {
		valid = valid || a == value
	}
	if !valid {
		return fmt.Errorf("valor %q não é aceito para %q", value, field)
	}
	b.mu.Lock()
	p := &b.x.privacy
	switch field {
	case "last":
		p.LastSeen = value
	case "online":
		p.Online = value
	case "profile":
		p.ProfilePhoto = value
	case "status":
		p.About = value
	case "readreceipts":
		p.ReadReceipts = value
	case "groupadd":
		p.GroupAdd = value
	case "calladd":
		p.CallAdd = value
	}
	b.mu.Unlock()
	return nil
}

// PairPhone devolve um código falso de 8 caracteres (o demo não pareia de verdade).
func (b *Backend) PairPhone(ctx context.Context, phone string) (string, error) {
	if err := b.begin(ctx, "pairphone", 600); err != nil {
		return "", err
	}
	if _, err := normPhone(phone); err != nil {
		return "", err
	}
	const abc = "ABCDEFGHJKLMNPQRSTVWXYZ23456789"
	code := make([]byte, 0, 9)
	for i := 0; i < 8; i++ {
		if i == 4 {
			code = append(code, '-')
		}
		code = append(code, abc[b.r.Intn(len(abc))])
	}
	return string(code), nil
}

// LinkPreview gera uma prévia sintética; hosts terminados em ".invalid" falham.
func (b *Backend) LinkPreview(ctx context.Context, raw string) (string, string, []byte, error) {
	if err := b.begin(ctx, "linkpreview", 500); err != nil {
		return "", "", nil, err
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", "", nil, errors.New("endereço inválido: só links http ou https")
	}
	host := strings.TrimPrefix(u.Hostname(), "www.")
	if strings.HasSuffix(host, ".invalid") {
		return "", "", nil, fmt.Errorf("não foi possível abrir o link: no such host %s", host)
	}
	title := "Página de exemplo — " + host
	desc := "Prévia gerada pelo modo demonstração para " + host + u.Path + ". Nenhum acesso à rede foi feito."
	return title, desc, sceneThumb(400, 300, int64(len(raw))*31), nil
}

var _ model.Extras = (*Backend)(nil)
