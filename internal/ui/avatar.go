package ui

import (
	"container/list"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gdkpixbuf/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// avatarCache guarda poucas texturas de foto de perfil (LRU com teto fixo).
type avatarCache struct {
	max   int
	ll    *list.List
	items map[string]*list.Element
	// pedidos ao backend já feitos nesta sessão (limitado: zera ao passar do teto)
	asked   map[string]bool
	queue   []string
	running int
	// contadores (autoteste)
	requests, failed int
	decodes          int // fotos decodificadas (falhas do cache)
}

type avEntry struct {
	key string
	tex *gdk.Texture
}

func newAvatarCache(max int) *avatarCache {
	return &avatarCache{max: max, ll: list.New(), items: map[string]*list.Element{}, asked: map[string]bool{}}
}

// texture devolve a textura da foto em path reduzida para size px (nil se falhar).
func (c *avatarCache) texture(path string, size int) *gdk.Texture {
	key := path + "@" + strconv.Itoa(size)
	if e, ok := c.items[key]; ok {
		c.ll.MoveToFront(e)
		return e.Value.(*avEntry).tex
	}
	if fileTooBig(path) {
		return nil
	}
	c.decodes++
	pb, err := gdkpixbuf.NewPixbufFromFileAtScale(path, size, size, false)
	if err != nil || pb == nil {
		return nil
	}
	tex := gdk.NewTextureForPixbuf(pb)
	c.items[key] = c.ll.PushFront(&avEntry{key: key, tex: tex})
	for c.ll.Len() > c.max {
		last := c.ll.Back()
		c.ll.Remove(last)
		delete(c.items, last.Value.(*avEntry).key)
	}
	return tex
}

func (c *avatarCache) clear() {
	c.ll.Init()
	clear(c.items)
}

// avatar é o círculo com foto ou iniciais coloridas.
type avatar struct {
	box   *gtk.Box
	lbl   *inkText // iniciais, centradas pela tinta
	pic   *gtk.Image
	ico   *gtk.Image
	size  int
	color string
	jid   string
}

func newAvatar(size int) *avatar {
	a := &avatar{size: size}
	a.box = gtk.NewBox(gtk.OrientationHorizontal, 0)
	a.box.AddCSSClass("avatar")
	a.box.SetSizeRequest(size, size)
	a.box.SetOverflow(gtk.OverflowHidden)
	a.box.SetVAlign(gtk.AlignCenter)
	a.box.SetHAlign(gtk.AlignCenter)
	a.box.SetHExpand(false)
	a.box.SetVExpand(false)
	a.lbl = newInkText("initials")
	a.lbl.da.SetHExpand(true)
	a.pic = gtk.NewImage()
	a.pic.SetPixelSize(size)
	a.pic.SetHExpand(true)
	a.ico = gtk.NewImageFromIconName("system-users-symbolic")
	a.ico.SetPixelSize(size / 2)
	a.ico.SetHExpand(true)
	a.ico.SetHAlign(gtk.AlignCenter)
	a.box.Append(a.lbl.da)
	a.box.Append(a.pic)
	a.box.Append(a.ico)
	a.pic.SetVisible(false)
	a.ico.SetVisible(false)
	return a
}

// set mostra a foto (se houver) ou as iniciais do nome.
func (av *avatar) set(a *App, jid, name, path string) {
	av.jid = jid
	if av.color != "" {
		av.box.RemoveCSSClass(av.color)
	}
	av.color = fmt.Sprintf("av%d", hashIndex(jid, len(lightPalette.Avatars)))
	av.box.AddCSSClass(av.color)
	if path != "" {
		if tex := a.avatars.texture(path, av.size*2); tex != nil {
			av.pic.SetFromPaintable(tex)
			av.pic.SetVisible(true)
			av.lbl.da.SetVisible(false)
			av.ico.SetVisible(false)
			return
		}
	}
	av.pic.Clear()
	av.pic.SetVisible(false)
	if isGroupJID(jid) && name == "" {
		av.ico.SetVisible(true)
		av.lbl.da.SetVisible(false)
	} else {
		av.ico.SetVisible(false)
		av.lbl.da.SetVisible(true)
		px := av.size * 2 / 5
		av.lbl.setMarkup(fmt.Sprintf(`<span size="%dpt">%s</span>`, px*3/4, escape(initials(name))))
	}
}

// setIcon mostra um ícone no lugar das iniciais (ex.: Arquivadas).
func (av *avatar) setIcon(name string) {
	if av.color != "" {
		av.box.RemoveCSSClass(av.color)
		av.color = ""
	}
	av.pic.Clear()
	av.pic.SetVisible(false)
	av.lbl.da.SetVisible(false)
	av.ico.SetFromIconName(name)
	av.ico.SetVisible(true)
}

const (
	avatarWorkers  = 3  // pedidos simultâneos ao backend
	avatarQueueMax = 48 // fila (as mais recentes = as visíveis agora)
)

// wantAvatar pede a foto de jid ao backend se não houver arquivo válido. Chamado só
// para o que está visível (linhas da lista ligadas, cabeçalho, painel). Cada JID é
// pedido no máximo uma vez por sessão (falhas não se repetem); poucos pedidos por vez.
func (a *App) wantAvatar(jid, path string) {
	c := a.avatars
	if jid == "" || !strings.Contains(jid, "@") || fileExists(path) || c.asked[jid] {
		return
	}
	if len(c.asked) > 4096 {
		clear(c.asked)
	}
	c.asked[jid] = true
	c.queue = append(c.queue, jid)
	if len(c.queue) > avatarQueueMax {
		// as mais antigas na fila já saíram da tela: podem ser pedidas de novo depois
		for _, j := range c.queue[:len(c.queue)-avatarQueueMax] {
			delete(c.asked, j)
		}
		c.queue = append([]string(nil), c.queue[len(c.queue)-avatarQueueMax:]...)
	}
	a.pumpAvatars()
}

func (a *App) pumpAvatars() {
	c := a.avatars
	for c.running < avatarWorkers && len(c.queue) > 0 {
		jid := c.queue[len(c.queue)-1]
		c.queue = c.queue[:len(c.queue)-1]
		c.running++
		c.requests++
		inBackground(func() (string, error) {
			ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
			defer cancel()
			return a.be.Avatar(ctx, jid)
		}, func(path string, err error) {
			c.running--
			defer a.pumpAvatars()
			if err != nil || path == "" || !fileExists(path) {
				c.failed++
				return
			}
			if ch, _ := a.st.Chat(jid); ch != nil && ch.AvatarPath != path {
				_ = a.st.SetChatAvatar(jid, path)
			}
			a.sidebar.chatChanged(jid, false)
			if a.chat.jid == jid {
				a.chat.refreshHeader()
			}
		})
	}
}
