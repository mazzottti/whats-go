package wa

import (
	"container/list"
	"strings"
	"sync"

	"go.mau.fi/whatsmeow/types"
)

// lru é um cache limitado e seguro para concorrência (nada de mapas ilimitados em RAM).
type lru[K comparable, V any] struct {
	mu    sync.Mutex
	max   int
	ll    *list.List
	items map[K]*list.Element
	gen   uint64 // muda a cada Delete/Clear (ver PutSince)
}

type lruEntry[K comparable, V any] struct {
	k K
	v V
}

func newLRU[K comparable, V any](max int) *lru[K, V] {
	return &lru[K, V]{max: max, ll: list.New(), items: make(map[K]*list.Element)}
}

func (c *lru[K, V]) Get(k K) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.items[k]; ok {
		c.ll.MoveToFront(e)
		return e.Value.(*lruEntry[K, V]).v, true
	}
	var zero V
	return zero, false
}

func (c *lru[K, V]) Put(k K, v V) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.put(k, v)
}

// Gen marca o momento em que se começa a calcular um valor a guardar com PutSince.
func (c *lru[K, V]) Gen() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gen
}

// PutSince só guarda se nada foi invalidado desde gen: o valor pode ter sido calculado com dado antigo.
func (c *lru[K, V]) PutSince(gen uint64, k K, v V) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if gen == c.gen {
		c.put(k, v)
	}
}

func (c *lru[K, V]) put(k K, v V) {
	if e, ok := c.items[k]; ok {
		e.Value.(*lruEntry[K, V]).v = v
		c.ll.MoveToFront(e)
		return
	}
	c.items[k] = c.ll.PushFront(&lruEntry[K, V]{k, v})
	for c.ll.Len() > c.max {
		last := c.ll.Back()
		c.ll.Remove(last)
		delete(c.items, last.Value.(*lruEntry[K, V]).k)
	}
}

func (c *lru[K, V]) Delete(k K) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	if e, ok := c.items[k]; ok {
		c.ll.Remove(e)
		delete(c.items, k)
	}
}

func (c *lru[K, V]) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	c.ll.Init()
	clear(c.items)
}

func (c *lru[K, V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}

// formatPhone formata o número de um JID de usuário: +55 11 91234-5678, +1 415-555-1234, +44 7911123456.
func formatPhone(user string) string {
	d := user
	for _, r := range d {
		if r < '0' || r > '9' {
			return user
		}
	}
	switch {
	case d == "":
		return ""
	case strings.HasPrefix(d, "55") && (len(d) == 12 || len(d) == 13):
		ddd, num := d[2:4], d[4:]
		cut := len(num) - 4
		return "+55 " + ddd + " " + num[:cut] + "-" + num[cut:]
	case strings.HasPrefix(d, "1") && len(d) == 11:
		return "+1 " + d[1:4] + "-" + d[4:7] + "-" + d[7:]
	case len(d) > 4:
		// sem regra local conhecida: separa um código de país provável (2 dígitos)
		return "+" + d[:2] + " " + d[2:]
	}
	return "+" + d
}

// normalizeJID tira o dispositivo, troca c.us por s.whatsapp.net e converte LID em número
// quando há mapeamento conhecido. lookup pode ser nil.
func normalizeJID(j types.JID, lookup func(types.JID) (types.JID, bool)) types.JID {
	if j.IsEmpty() {
		return j
	}
	j = j.ToNonAD()
	switch j.Server {
	case types.LegacyUserServer:
		j.Server = types.DefaultUserServer
	case types.HiddenUserServer:
		if lookup != nil {
			if pn, ok := lookup(j); ok && !pn.IsEmpty() {
				pn = pn.ToNonAD()
				pn.Server = types.DefaultUserServer
				return pn
			}
		}
	}
	return j
}

// lidToPN consulta o mapeamento LID→número da whatsmeow, com cache limitado.
func (c *Client) lidToPN(lid types.JID) (types.JID, bool) {
	key := lid.User
	if v, ok := c.lidCache.Get(key); ok {
		return v, true
	}
	cli := c.wa()
	if cli == nil || cli.Store == nil || cli.Store.LIDs == nil {
		return types.EmptyJID, false
	}
	pn, err := cli.Store.LIDs.GetPNForLID(c.bg(), lid.ToNonAD())
	if err != nil || pn.IsEmpty() {
		// Não guarda a falta: o mapeamento costuma chegar depois (histórico, mensagem com sender_pn).
		// A whatsmeow já mantém cache em memória dessa consulta.
		return types.EmptyJID, false
	}
	c.lidCache.Put(key, pn)
	return pn, true
}

func (c *Client) norm(j types.JID) types.JID { return normalizeJID(j, c.lidToPN) }

// normStr normaliza um JID em texto (devolve o texto original se não for JID válido).
func (c *Client) normStr(s string) string {
	j, err := types.ParseJID(s)
	if err != nil || j.IsEmpty() {
		return s
	}
	return c.norm(j).String()
}

func (c *Client) selfJID() types.JID {
	cli := c.wa()
	if cli == nil || cli.Store == nil || cli.Store.ID == nil {
		return types.EmptyJID
	}
	return cli.Store.ID.ToNonAD()
}

func (c *Client) self() types.JID { return c.selfJID() }

func (c *Client) isSelf(j types.JID) bool {
	if j.IsEmpty() {
		return false
	}
	self := c.selfJID()
	if !self.IsEmpty() && j.User == self.User {
		return true
	}
	cli := c.wa()
	return cli != nil && cli.Store != nil && !cli.Store.LID.IsEmpty() && j.User == cli.Store.LID.User
}

// DisplayName resolve nome de exibição: contato salvo > nome comercial > push name > número.
// Grupos: assunto gravado no store. Rápido (cache limitado + SQLite local).
func (c *Client) DisplayName(jid string) string {
	if v, ok := c.names.Get(jid); ok {
		return v
	}
	gen := c.names.Gen()
	name := c.resolveName(jid)
	// identificador oculto (LID) ainda sem dono conhecido: não guarda, o dono costuma chegar depois
	if name != "" && !(strings.HasSuffix(jid, "@lid") && strings.HasPrefix(jid, name+"@")) {
		c.names.PutSince(gen, jid, name)
	}
	return name
}

func (c *Client) resolveName(jid string) string {
	j, err := types.ParseJID(jid)
	if err != nil || j.IsEmpty() {
		return jid
	}
	if j.Server == types.GroupServer || j.Server == types.BroadcastServer || j.Server == types.NewsletterServer {
		if ch, err := c.store.Chat(jid); err == nil && ch != nil && ch.Name != "" {
			return ch.Name
		}
		if j.Server == types.GroupServer {
			return "Grupo"
		}
		return j.User
	}
	j = c.norm(j)
	if c.isSelf(j) {
		return "Você"
	}
	cli := c.wa()
	if cli != nil && cli.Store != nil && cli.Store.Contacts != nil {
		ctx := c.bg()
		info, err := cli.Store.Contacts.GetContact(ctx, j)
		if (err != nil || !info.Found) && j.Server == types.DefaultUserServer && cli.Store.LIDs != nil {
			// o contato pode estar gravado só sob o LID
			if lid, err2 := cli.Store.LIDs.GetLIDForPN(ctx, j); err2 == nil && !lid.IsEmpty() {
				info, err = cli.Store.Contacts.GetContact(ctx, lid)
			}
		}
		if err == nil && info.Found {
			switch {
			case info.FullName != "":
				return info.FullName
			case info.FirstName != "":
				return info.FirstName
			case info.BusinessName != "":
				return info.BusinessName
			case info.PushName != "":
				return info.PushName
			}
			if j.Server == types.HiddenUserServer && info.RedactedPhone != "" {
				return info.RedactedPhone
			}
		}
	}
	if j.Server == types.DefaultUserServer {
		return formatPhone(j.User)
	}
	return j.User
}

// forgetName invalida o cache de nome de um JID (e da variante normalizada).
func (c *Client) forgetName(j types.JID) {
	c.names.Delete(j.ToNonAD().String())
	c.names.Delete(c.norm(j).String())
}

// refreshChatName recalcula o nome de uma conversa existente e emite EvChat se mudou.
func (c *Client) refreshChatName(jid string) {
	ch, err := c.store.Chat(jid)
	if err != nil || ch == nil || ch.IsGroup {
		return
	}
	c.names.Delete(jid)
	name := c.DisplayName(jid)
	if betterName(ch.Name, name) {
		if err := c.store.SetChatName(jid, name); err == nil {
			c.emit(evChat(jid))
		}
	}
}

// refreshAllChatNames recalcula nomes de todas as conversas individuais (após sincronizar contatos).
func (c *Client) refreshAllChatNames() {
	c.names.Clear()
	changed := false
	for _, arch := range []bool{false, true} {
		chats, err := c.store.Chats(arch)
		if err != nil {
			continue
		}
		for _, ch := range chats {
			if ch.IsGroup {
				continue
			}
			name := c.DisplayName(ch.JID)
			if betterName(ch.Name, name) {
				if c.store.SetChatName(ch.JID, name) == nil {
					changed = true
				}
			}
		}
	}
	if changed {
		c.emit(evChatsReset())
	}
}

// betterName diz se name deve substituir o nome atual da conversa. O número formatado é só o
// último recurso: não apaga um nome que veio do histórico (displayName) ou de antes.
func betterName(cur, name string) bool {
	if name == "" || name == cur {
		return false
	}
	return !strings.HasPrefix(name, "+") || cur == "" || strings.HasPrefix(cur, "+")
}
