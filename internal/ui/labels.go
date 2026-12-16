package ui

import (
	"errors"
	"fmt"
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// Etiquetas das conversas (model.Labels): pílulas sob a prévia de cada conversa, filtros
// acima da lista (na mesma fileira de Todas / Não lidas / Grupos) e a janelinha
// "Etiquetas de …" do menu de contexto. A lista inteira usa duas consultas (Labels e
// ChatLabels), refeitas só quando as etiquetas mudam (EvLabels) ou uma conversa é apagada.

// Textos das etiquetas.
const (
	labelMenuText     = "Etiquetas…"
	labelTitle        = "Etiquetas de %s"
	labelNewText      = "+ Nova etiqueta…"
	labelEditText     = "Editar nomes e cores"
	labelDoneText     = "Concluir"
	labelCreateText   = "Criar"
	labelNamePH       = "Nome da etiqueta"
	labelNoneText     = "Nenhuma etiqueta ainda."
	labelEmptyFilter  = "Nenhuma conversa com a etiqueta %s"
	labelDelTitle     = "Excluir a etiqueta?"
	labelDelText      = "“%s” sai de %s, aqui e no celular."
	labelDelAction    = "Excluir"
	labelDelTip       = "Excluir etiqueta"
	labelColorTip     = "Trocar a cor"
	labelNotSynced    = "A etiqueta foi salva neste computador, mas o celular não recebeu a mudança. Confira a conexão."
	labelFilterPrefix = "label:"
	// labelMoreW reserva espaço para o "+N" ao decidir quantas pílulas cabem na linha.
	labelMoreW = 30
)

// labelCount é o contador "N conversas" (janelinha e linha Arquivadas).
func labelCount(n int) string {
	return fmt.Sprintf(i18n.N(n, "%d conversa", "%d conversas"), n)
}

func labelClass(color int) string {
	if color < 0 {
		color = -color
	}
	return fmt.Sprintf("label-c%d", color%model.LabelColors)
}

// setClass troca a classe de cor guardada em *cur por cls.
func setClass(w gtk.Widgetter, cur *string, cls string) {
	if *cur == cls {
		return
	}
	b := gtk.BaseWidget(w)
	if *cur != "" {
		b.RemoveCSSClass(*cur)
	}
	b.AddCSSClass(cls)
	*cur = cls
}

func labelDot(color int, big bool) *gtk.Box {
	d := gtk.NewBox(gtk.OrientationHorizontal, 0)
	d.AddCSSClass("label-dot")
	if big {
		d.AddCSSClass("big")
	}
	d.AddCSSClass(labelClass(color))
	d.SetVAlign(gtk.AlignCenter)
	d.SetHAlign(gtk.AlignCenter)
	return d
}

// labels devolve as etiquetas do backend, ou nil se ele não as oferece.
func (a *App) labels() model.Labels {
	l, _ := a.be.(model.Labels)
	return l
}

// runLabel é como run, mas a mudança que valeu só aqui vira um aviso próprio.
func (a *App) runLabel(action string, fn func() error) {
	a.bg.Add(1)
	go func() {
		defer a.bg.Done()
		if err := fn(); err != nil {
			coreglib.IdleAdd(func() {
				if errors.Is(err, model.ErrLabelNotSynced) {
					a.toast.show(i18n.T(labelNotSynced))
					return
				}
				a.showError(action, err)
			})
		}
	}()
}

// labelState são as etiquetas carregadas na barra lateral.
type labelState struct {
	list   []model.Label
	byID   map[string]*model.Label
	chats  map[string][]string // conversa → ids
	loaded bool

	scroll   *gtk.ScrolledWindow // filtros das etiquetas (rolam na horizontal)
	chipBox  *gtk.Box
	chips    map[string]*gtk.ToggleButton
	building bool // syncChips mexendo nos botões: ignora os sinais

	dlg *labelDialog
}

// tagLine é a linha de pílulas de uma conversa (criada na primeira vez que a linha precisa).
type tagLine struct {
	box   *gtk.Box
	pills []*gtk.Label
	cls   []string
	more  *gtk.Label
}

// initLabels põe os filtros das etiquetas na fileira de filtros (escondidos sem etiquetas).
func (s *sidebar) initLabels() {
	l := &s.lab
	l.chips = map[string]*gtk.ToggleButton{}
	l.chipBox = hbox(8)
	l.scroll = gtk.NewScrolledWindow()
	l.scroll.SetPolicy(gtk.PolicyAutomatic, gtk.PolicyNever)
	l.scroll.SetHExpand(true)
	l.scroll.SetPropagateNaturalHeight(true)
	l.scroll.SetChild(l.chipBox)
	l.scroll.SetVisible(false)
	// a roda do mouse (vertical) rola os filtros para o lado
	sc := gtk.NewEventControllerScroll(gtk.EventControllerScrollVertical)
	sc.ConnectScroll(func(dx, dy float64) bool {
		adj := l.scroll.HAdjustment()
		adj.SetValue(adj.Value() + dy*40)
		return true
	})
	l.scroll.AddController(sc)
	s.filters.Append(l.scroll)
}

// loadLabels relê as etiquetas e as marcações (duas consultas para a lista inteira).
func (s *sidebar) loadLabels() {
	l := &s.lab
	l.loaded = true
	l.list, l.chats = nil, nil
	clear(l.byID)
	lb := s.a.labels()
	if lb == nil {
		return
	}
	list, err := lb.Labels()
	if err != nil {
		return
	}
	chats, err := lb.ChatLabels()
	if err != nil {
		return
	}
	l.list, l.chats = list, chats
	if l.byID == nil {
		l.byID = map[string]*model.Label{}
	}
	for i := range l.list {
		l.byID[l.list[i].ID] = &l.list[i]
	}
}

// ensureLabels carrega as etiquetas se preciso (início e depois de apagar uma conversa).
func (s *sidebar) ensureLabels() {
	if s.lab.loaded {
		return
	}
	first := s.lab.list == nil && len(s.lab.chips) == 0
	s.loadLabels()
	if first {
		s.syncChips()
	}
}

// labelsChanged: EvLabels. Relê, refaz os filtros e religa todas as linhas.
func (s *sidebar) labelsChanged() {
	s.loadLabels()
	s.syncChips()
	s.order = nil // religa todas as linhas (as pílulas não entram em sameChat)
	s.reload()
	if d := s.lab.dlg; d != nil {
		d.fill()
	}
}

// syncChips refaz um filtro por etiqueta. Se a etiqueta filtrada sumiu, volta para Todas.
func (s *sidebar) syncChips() {
	l := &s.lab
	active := strings.TrimPrefix(s.filter, labelFilterPrefix)
	if !strings.HasPrefix(s.filter, labelFilterPrefix) {
		active = ""
	}
	l.building = true
	for _, b := range l.chips {
		b.SetGroup(nil)
	}
	clear(l.chips)
	removeAll(l.chipBox)
	all := s.chips[""]
	for _, lab := range l.list {
		b := gtk.NewToggleButtonWithLabel(lab.Name)
		b.AddCSSClass("chip")
		b.AddCSSClass("label-chip")
		b.AddCSSClass(labelClass(lab.Color))
		b.SetGroup(all)
		id := lab.ID
		if id == active {
			b.SetActive(true)
		}
		b.ConnectToggled(func() {
			if !l.building && b.Active() {
				s.filter = labelFilterPrefix + id
				s.reload()
			}
		})
		l.chips[id] = b
		l.chipBox.Append(b)
	}
	l.building = false
	l.scroll.SetVisible(len(l.list) > 0)
	if active != "" && l.chips[active] == nil {
		s.filter = ""
		all.SetActive(true) // o sinal de Todas recarrega a lista
	}
}

// labelPass diz se a conversa passa no filtro de etiqueta (sem filtro de etiqueta, passa).
func (s *sidebar) labelPass(jid string) bool {
	id, ok := strings.CutPrefix(s.filter, labelFilterPrefix)
	if !ok {
		return true
	}
	for _, x := range s.lab.chats[jid] {
		if x == id {
			return true
		}
	}
	return false
}

// labelEmpty é o texto da lista vazia no filtro de etiqueta ("" sem esse filtro).
func (s *sidebar) labelEmpty() string {
	id, ok := strings.CutPrefix(s.filter, labelFilterPrefix)
	if !ok {
		return ""
	}
	name := ""
	if l := s.lab.byID[id]; l != nil {
		name = l.Name
	}
	return fmt.Sprintf(i18n.T(labelEmptyFilter), name)
}

// bindTags mostra as etiquetas da conversa sob a prévia; as que não cabem viram "+N".
func (s *sidebar) bindTags(r *chatRow, jid string) {
	ids := s.lab.chats[jid]
	t := r.tags
	if len(ids) == 0 {
		if t != nil {
			t.box.SetVisible(false)
		}
		return
	}
	if t == nil {
		t = &tagLine{box: hbox(4, "label-tags"), more: label("", "label-more")}
		t.box.Append(t.more)
		r.text.Append(t.box)
		r.tags = t
	}
	t.box.SetVisible(true)
	for len(t.pills) < len(ids) {
		p := ellipsized("", "label-pill")
		p.SetWidthChars(-1)
		p.SetMaxWidthChars(16)
		p.SetVAlign(gtk.AlignCenter)
		t.box.InsertChildAfter(p, t.lastPill())
		t.pills = append(t.pills, p)
		t.cls = append(t.cls, "")
	}
	avail := s.view.Width() - 125 // avatar, margens e folga
	if avail < 120 {
		avail = 200
	}
	used, shown := 0, 0
	for i, p := range t.pills {
		if i >= len(ids) || shown < i {
			p.SetVisible(false)
			continue
		}
		lab := s.lab.byID[ids[i]]
		if lab == nil {
			p.SetVisible(false)
			continue
		}
		p.SetText(lab.Name)
		setClass(p, &t.cls[i], labelClass(lab.Color))
		p.SetVisible(true)
		_, nat, _, _ := p.Measure(gtk.OrientationHorizontal, -1)
		reserve := 0
		if i < len(ids)-1 {
			reserve = labelMoreW
		}
		if shown > 0 && used+nat+reserve > avail {
			p.SetVisible(false)
			continue
		}
		used += nat + 4
		shown++
	}
	if rest := len(ids) - shown; rest > 0 {
		t.more.SetText(fmt.Sprintf("+%d", rest))
		t.more.SetVisible(true)
	} else {
		t.more.SetVisible(false)
	}
}

// lastPill é o widget depois do qual entra a próxima pílula (nil = no início).
func (t *tagLine) lastPill() gtk.Widgetter {
	if n := len(t.pills); n > 0 {
		return t.pills[n-1]
	}
	return nil
}

// --- janelinha "Etiquetas de …" ------------------------------------------------------

type labelDialog struct {
	s    *sidebar
	jid  string
	win  *gtk.Window
	list *gtk.Box
	foot *gtk.Box
	edit bool
	form bool // formulário de etiqueta nova aberto
	rows map[string]*labelDlgRow

	newEntry *gtk.Entry
	newColor int
	newBtn   *gtk.Button
	swatches []*gtk.ToggleButton
}

type labelDlgRow struct {
	check *gtk.CheckButton
	count *gtk.Label
	entry *gtk.Entry  // modo de edição
	dot   *gtk.Button // modo de edição: troca a cor
	del   *gtk.Button // modo de edição
}

// showLabels abre a janelinha das etiquetas da conversa.
func (s *sidebar) showLabels(jid string) {
	a := s.a
	if s.lab.dlg != nil {
		a.closeWindow(s.lab.dlg.win)
		s.lab.dlg = nil
	}
	win, body := a.newDialog(fmt.Sprintf(i18n.T(labelTitle), a.chatName(jid)), 380, -1)
	d := &labelDialog{s: s, jid: jid, win: win, rows: map[string]*labelDlgRow{}}
	d.list = vbox(0)
	body.Append(d.list)
	d.foot = vbox(2, "label-foot", "label-sep")
	body.Append(d.foot)
	s.lab.dlg = d
	a.onWindowClosed(win, func() {
		if s.lab.dlg == d {
			s.lab.dlg = nil
		}
	})
	d.fill()
	win.Present()
}

// fill refaz as linhas e o rodapé (preserva os nomes que estão sendo digitados).
func (d *labelDialog) fill() {
	s, a := d.s, d.s.a
	typed := map[string]string{}
	for id, r := range d.rows {
		if r.entry != nil {
			typed[id] = r.entry.Text()
		}
	}
	if gtk.BaseWidget(d.list).StateFlags()&gtk.StateFlagFocusWithin != 0 {
		d.win.SetFocus(nil)
	}
	removeAll(d.list)
	clear(d.rows)
	mine := map[string]bool{}
	for _, id := range s.lab.chats[d.jid] {
		mine[id] = true
	}
	if len(s.lab.list) == 0 {
		l := label(i18n.T(labelNoneText), "label-count")
		row := hbox(0, "label-row")
		row.Append(l)
		d.list.Append(row)
	}
	for _, lab := range s.lab.list {
		r := &labelDlgRow{}
		row := hbox(12, "label-row")
		id, color, name := lab.ID, lab.Color, lab.Name
		if d.edit {
			r.dot = gtk.NewButton()
			r.dot.AddCSSClass("flat")
			r.dot.AddCSSClass("label-swatch")
			r.dot.SetChild(labelDot(color, true))
			r.dot.SetTooltipText(i18n.T(labelColorTip))
			r.dot.SetVAlign(gtk.AlignCenter)
			dot := r.dot
			r.dot.ConnectClicked(func() { d.pickColor(dot, id, name, color) })
			row.Append(r.dot)
			r.entry = gtk.NewEntry()
			r.entry.SetHExpand(true)
			r.entry.SetText(name)
			if t, ok := typed[id]; ok {
				r.entry.SetText(t)
			}
			setAccessibleLabel(r.entry, i18n.T(labelNamePH))
			e := r.entry
			r.entry.ConnectActivate(func() { d.rename(id, e.Text(), color) })
			row.Append(r.entry)
			r.del = iconButton("user-trash-symbolic", i18n.T(labelDelTip), func() { d.remove(id, name, lab.Count) })
			row.Append(r.del)
		} else {
			r.check = gtk.NewCheckButton()
			r.check.SetActive(mine[id])
			setAccessibleLabel(r.check, name)
			ck := r.check
			r.check.ConnectToggled(func() {
				on := ck.Active()
				lb := a.labels()
				if lb == nil {
					return
				}
				a.runLabel("marcar a etiqueta", func() error { return lb.SetChatLabel(d.jid, id, on) })
			})
			row.Append(r.check)
			row.Append(labelDot(color, false))
			n := ellipsized(name)
			n.SetHExpand(true)
			row.Append(n)
			r.count = label(labelCount(lab.Count), "label-count")
			row.Append(r.count)
			clickable(n, func() { ck.SetActive(!ck.Active()) })
		}
		d.rows[id] = r
		d.list.Append(row)
	}
	d.fillFoot()
}

// fillFoot monta o rodapé: links, formulário de etiqueta nova ou "Concluir".
func (d *labelDialog) fillFoot() {
	if gtk.BaseWidget(d.foot).StateFlags()&gtk.StateFlagFocusWithin != 0 {
		d.win.SetFocus(nil)
	}
	removeAll(d.foot)
	d.newEntry, d.newBtn, d.swatches = nil, nil, nil
	link := func(text, cls string, fn func()) *gtk.Button {
		b := gtk.NewButtonWithLabel(i18n.T(text))
		b.AddCSSClass("flat")
		b.AddCSSClass(cls)
		if l, ok := b.Child().(*gtk.Label); ok {
			l.SetXAlign(0)
		}
		b.ConnectClicked(fn)
		d.foot.Append(b)
		return b
	}
	switch {
	case d.edit:
		b := link(labelDoneText, "label-new", d.finishEdit)
		b.SetHAlign(gtk.AlignEnd)
	case d.form:
		form := vbox(10, "label-form")
		d.newEntry = gtk.NewEntry()
		d.newEntry.SetPlaceholderText(i18n.T(labelNamePH))
		setAccessibleLabel(d.newEntry, i18n.T(labelNamePH))
		d.newEntry.ConnectActivate(d.create)
		form.Append(d.newEntry)
		pal := hbox(4)
		for c := 0; c < model.LabelColors; c++ {
			sw := gtk.NewToggleButton()
			sw.AddCSSClass("flat")
			sw.AddCSSClass("label-swatch")
			sw.SetChild(labelDot(c, true))
			if len(d.swatches) > 0 {
				sw.SetGroup(d.swatches[0])
			}
			sw.SetActive(c == d.newColor)
			c := c
			sw.ConnectToggled(func() {
				if sw.Active() {
					d.newColor = c
				}
			})
			d.swatches = append(d.swatches, sw)
			pal.Append(sw)
		}
		form.Append(pal)
		btns := hbox(10)
		btns.SetHAlign(gtk.AlignEnd)
		cancel := gtk.NewButtonWithLabel(i18n.T("Cancelar"))
		cancel.AddCSSClass("secondary")
		cancel.ConnectClicked(func() { d.form = false; d.fillFoot() })
		d.newBtn = gtk.NewButtonWithLabel(i18n.T(labelCreateText))
		d.newBtn.AddCSSClass("primary")
		d.newBtn.ConnectClicked(d.create)
		btns.Append(cancel)
		btns.Append(d.newBtn)
		form.Append(btns)
		d.foot.Append(form)
		d.newEntry.GrabFocus()
	default:
		link(labelNewText, "label-new", func() {
			d.form = true
			d.newColor = len(d.s.lab.list) % model.LabelColors
			d.fillFoot()
		})
		if len(d.s.lab.list) > 0 {
			link(labelEditText, "label-edit", func() { d.edit = true; d.fill() })
		}
	}
}

// create cria a etiqueta do formulário e já marca a conversa com ela.
func (d *labelDialog) create() {
	a, lb := d.s.a, d.s.a.labels()
	if lb == nil || d.newEntry == nil {
		return
	}
	name := strings.TrimSpace(d.newEntry.Text())
	if name == "" {
		d.newEntry.GrabFocus()
		return
	}
	color, jid := d.newColor, d.jid
	d.form = false
	d.fillFoot()
	a.runLabel("criar a etiqueta", func() error {
		id, err := lb.CreateLabel(name, color)
		if id == "" {
			return err
		}
		if err2 := lb.SetChatLabel(jid, id, true); err == nil {
			err = err2
		}
		return err
	})
}

func (d *labelDialog) rename(id, name string, color int) {
	name = strings.TrimSpace(name)
	lab := d.s.lab.byID[id]
	lb := d.s.a.labels()
	if lb == nil || lab == nil || name == "" || name == lab.Name {
		return
	}
	d.s.a.runLabel("renomear a etiqueta", func() error { return lb.EditLabel(id, name, color) })
}

// finishEdit grava os nomes alterados e volta para as caixas de marcar.
func (d *labelDialog) finishEdit() {
	for id, r := range d.rows {
		if r.entry != nil {
			if lab := d.s.lab.byID[id]; lab != nil {
				d.rename(id, r.entry.Text(), lab.Color)
			}
		}
	}
	d.edit = false
	d.fill()
}

// pickColor abre a paleta ao lado da bolinha.
func (d *labelDialog) pickColor(anchor *gtk.Button, id, name string, cur int) {
	a := d.s.a
	pal := hbox(4, "ask-box")
	for c := 0; c < model.LabelColors; c++ {
		b := gtk.NewButton()
		b.AddCSSClass("flat")
		b.AddCSSClass("label-swatch")
		if c == cur%model.LabelColors {
			b.AddCSSClass("current")
		}
		b.SetChild(labelDot(c, true))
		c := c
		b.ConnectClicked(func() {
			a.closePopup()
			if lb := a.labels(); lb != nil && c != cur {
				a.runLabel("trocar a cor da etiqueta", func() error { return lb.EditLabel(id, name, c) })
			}
		})
		pal.Append(b)
	}
	x, y := below(anchor)
	a.popup(anchor, x, y, pal, nil)
}

func (d *labelDialog) remove(id, name string, count int) {
	a := d.s.a
	a.confirm(i18n.T(labelDelTitle), fmt.Sprintf(i18n.T(labelDelText), name, labelCount(count)), i18n.T(labelDelAction), func() {
		if lb := a.labels(); lb != nil {
			a.runLabel("excluir a etiqueta", func() error { return lb.DeleteLabel(id) })
		}
	})
}

// shotLabels abre a janelinha das etiquetas para as capturas (--shot-dialog labels[-edit|-new]).
func (a *App) shotLabels(name string) {
	s := a.sidebar
	s.ensureLabels()
	for _, jid := range s.order {
		if len(s.lab.chats[jid]) > 1 {
			s.showLabels(jid)
			break
		}
	}
	d := s.lab.dlg
	if d == nil {
		return
	}
	switch name {
	case "labels-edit":
		d.edit = true
		d.fill()
	case "labels-new":
		d.form = true
		d.fillFoot()
		d.newEntry.SetText("Viagem de férias") // i18n: não traduz
	}
}
