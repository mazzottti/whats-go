package ui

import (
	"fmt"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// Álbum: como no WhatsApp, 4 ou mais fotos/vídeos seguidos do mesmo remetente, enviados
// em lote, aparecem num único balão com grade 2×2.
//
// O modelo continua com uma linha (msgRow) por mensagem: a primeira da sequência (líder)
// desenha a grade; as demais ficam vazias e ocultas (row.SetVisible(false)), mas seguem em
// cv.rows/cv.byID, então busca, "ir para a mensagem" e favoritas continuam achando a linha
// (revealRow destaca o álbum). regroup recalcula os papéis depois de toda mudança na janela.

const (
	albumMin  = 4   // mínimo de mídias para agrupar
	albumGap  = 120 // s: intervalo máximo entre vizinhas
	albumSide = 148 // px: lado de cada célula da grade
)

// albumable diz se a mensagem pode fazer parte de um álbum: imagem ou vídeo (GIF não),
// sem legenda, sem citação, não encaminhada, não temporária de visualização única e já
// decifrada.
func albumable(m *model.Message) bool {
	if m.Type != model.TypeImage && m.Type != model.TypeVideo {
		return false
	}
	if strings.TrimSpace(m.Text) != "" || m.QuotedID != "" || m.Forwarded || m.ViewOnce {
		return false
	}
	return !parseExtra(m.Extra).Pending
}

// albumLinked diz se b (logo depois de a na conversa) continua o álbum de a. O separador
// de não lidas em b quebra a sequência ali.
func albumLinked(a, b *msgRow) bool {
	return b.unreadSep == 0 && a.m.FromMe == b.m.FromMe && a.m.SenderJID == b.m.SenderJID &&
		sameDay(a.m.TS, b.m.TS) && b.m.TS >= a.m.TS && b.m.TS-a.m.TS <= albumGap
}

func sameRows(a, b []*msgRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// regroup recalcula os álbuns da janela carregada e refaz só as linhas cujo papel mudou
// (líder, membro oculto ou mensagem avulsa). Com measure, devolve quanto a altura total
// dessas linhas variou (para a preservação da posição de leitura).
func (cv *chatView) regroup(measure func(*msgRow) float64) float64 {
	type change struct {
		i     int
		album []*msgRow
		head  *msgRow
	}
	var ch []change
	n := len(cv.rows)
	for i := 0; i < n; {
		j := i + 1
		if albumable(&cv.rows[i].m) {
			for j < n && albumable(&cv.rows[j].m) && albumLinked(cv.rows[j-1], cv.rows[j]) {
				j++
			}
		}
		run := cv.rows[i:j]
		if len(run) >= albumMin {
			grp := append([]*msgRow(nil), run...)
			for k, r := range grp {
				if k == 0 {
					if r.albumHead != nil || !sameRows(r.album, grp) {
						ch = append(ch, change{i + k, grp, nil})
					}
				} else if r.albumHead != grp[0] || r.album != nil {
					ch = append(ch, change{i + k, nil, grp[0]})
				}
			}
		} else {
			for k, r := range run {
				if r.album != nil || r.albumHead != nil {
					ch = append(ch, change{i + k, nil, nil})
				}
			}
		}
		i = j
	}
	if len(ch) == 0 {
		return 0
	}
	delta := 0.0
	if measure != nil {
		for _, c := range ch {
			delta -= measure(cv.rows[c.i])
		}
	}
	for _, c := range ch {
		r := cv.rows[c.i]
		r.album, r.albumHead = c.album, c.head
	}
	// membros primeiro: o líder, refeito depois, liga os tiques da última mensagem
	for _, c := range ch {
		if c.head != nil {
			cv.rebuildRow(c.i)
		}
	}
	for _, c := range ch {
		if c.head == nil {
			cv.rebuildRow(c.i)
		}
	}
	if measure != nil {
		for _, c := range ch {
			delta += measure(cv.rows[c.i])
		}
	}
	return delta
}

// albumGrid monta a grade do álbum da linha líder r: até 4 células e, com mais de 4
// mídias, "+N" na quarta (N conta a própria quarta entre as restantes). O rodapé
// (estrela, horário, tiques) é o da última mensagem do grupo. Devolve também as
// células, na ordem de r.album, para o menu de contexto saber qual foi clicada.
func (cv *chatView) albumGrid(r *msgRow) (gtk.Widgetter, []*gtk.Overlay) {
	rows := r.album
	last := rows[len(rows)-1]
	r.cellOpen = nil
	for _, mr := range rows[1:] {
		mr.tk = nil // os tiques passam a ser os do rodapé refeito abaixo
	}
	grid := gtk.NewGrid()
	grid.AddCSSClass("album")
	grid.SetRowSpacing(3)
	grid.SetColumnSpacing(3)
	grid.SetHAlign(gtk.AlignStart)
	shown := rows
	if len(shown) > 4 {
		shown = shown[:4]
	}
	cells := make([]*gtk.Overlay, len(shown))
	for k, mr := range shown {
		more := 0
		if k == 3 && len(rows) > 4 {
			more = len(rows) - 3
		}
		open := func() {
			if !mr.dead {
				cv.openMedia(mr)
			}
		}
		cells[k] = cv.albumCell(mr, more, open)
		r.cellOpen = append(r.cellOpen, open)
		grid.Attach(cells[k], k%2, k/2, 1, 1)
	}
	ov := gtk.NewOverlay()
	ov.SetChild(grid)
	foot := cv.meta(last)
	foot.AddCSSClass("media-footer")
	foot.SetMarginEnd(0)
	ov.AddOverlay(foot)
	return ov, cells
}

// albumCell é uma célula da grade. A textura é a miniatura embutida (desfocada) ou o
// arquivo já baixado reduzido ao tamanho da célula: nunca a imagem inteira.
func (cv *chatView) albumCell(mr *msgRow, more int, open func()) *gtk.Overlay {
	m := &mr.m
	pic := gtk.NewPicture()
	pic.SetContentFit(gtk.ContentFitCover)
	pic.SetCanShrink(true)
	pic.SetSizeRequest(albumSide, albumSide)
	downloaded := m.Type == model.TypeImage && fileExists(m.MediaPath)
	var tex gdk.Paintabler
	if downloaded {
		w, h := coverSize(m.Width, m.Height, albumSide)
		if t := fileTexture(m.MediaPath, w, h); t != nil {
			tex = t
		}
	}
	if tex == nil {
		if t := thumbTexture(m.Thumb, true); t != nil {
			tex = t
		}
	}
	if tex != nil {
		pic.SetPaintable(tex)
	}
	ov := gtk.NewOverlay()
	ov.SetChild(pic)
	ov.SetOverflow(gtk.OverflowHidden)
	ov.AddCSSClass("media-pic")
	ov.AddCSSClass("album-cell")
	switch {
	case more > 0:
		dark := vbox(0, "album-more")
		n := label("+"+itoa(more), "album-more-n")
		n.SetVExpand(true)
		n.SetHExpand(true)
		n.SetXAlign(0.5)
		n.SetHAlign(gtk.AlignCenter)
		dark.Append(n)
		dark.SetCanTarget(false)
		ov.AddOverlay(dark)
	case cv.dl[m.ID] != dlNone:
		ov.AddOverlay(cv.cellPill(m))
	case m.Type == model.TypeVideo:
		play := vbox(0, "play-overlay", "small")
		play.SetHAlign(gtk.AlignCenter)
		play.SetVAlign(gtk.AlignCenter)
		ic := icon("media-playback-start-symbolic", 20)
		ic.SetVExpand(true)
		play.Append(ic)
		play.SetCanTarget(false)
		ov.AddOverlay(play)
	case !downloaded:
		ov.AddOverlay(cv.cellPill(m))
	}
	if m.Type == model.TypeVideo && more == 0 && m.Duration > 0 {
		d := hbox(4, "media-dur")
		d.Append(icon("camera-video-symbolic", 14))
		d.Append(label(duration(m.Duration)))
		d.SetHAlign(gtk.AlignStart)
		d.SetVAlign(gtk.AlignEnd)
		d.SetCanTarget(false)
		ov.AddOverlay(d)
	}
	clickable(ov, open)
	return ov
}

// cellPill é a versão compacta (só ícone) da pílula de download, para as células.
func (cv *chatView) cellPill(m *model.Message) gtk.Widgetter {
	p := hbox(0, "dl-pill", "small")
	switch cv.dl[m.ID] {
	case dlBusy:
		sp := gtk.NewSpinner()
		sp.SetSizeRequest(18, 18)
		sp.Start()
		p.Append(sp)
		p.SetTooltipText(i18n.T("Baixando…"))
	case dlError:
		p.Append(icon("view-refresh-symbolic", 18))
		p.AddCSSClass("error")
		p.SetTooltipText(i18n.T("Não foi possível baixar. Clique para tentar de novo."))
	default:
		p.Append(icon(iconDownload, 18))
		if s := humanSize(m.FileSize); s != "" {
			p.SetTooltipText(fmt.Sprintf(i18n.T("Baixar (%s)"), s))
		}
	}
	p.SetHAlign(gtk.AlignCenter)
	p.SetVAlign(gtk.AlignCenter)
	p.SetCanTarget(false)
	return p
}

// coverSize é o tamanho que cobre um quadrado de lado side mantendo a proporção w×h.
func coverSize(w, h, side int) (int, int) {
	if w <= 0 || h <= 0 {
		return side, side
	}
	if w >= h {
		return max(side*w/h, side), side
	}
	return side, max(side*h/w, side)
}

// cellAt devolve a linha da célula sob (x, y) (coordenadas em bubble), ou nil.
func cellAt(bubble *gtk.Box, cells []*gtk.Overlay, rows []*msgRow, x, y float64) *msgRow {
	for k, c := range cells {
		b, ok := c.ComputeBounds(bubble)
		if !ok {
			continue
		}
		bx, by := float64(b.X()), float64(b.Y())
		if x >= bx && x < bx+float64(b.Width()) && y >= by && y < by+float64(b.Height()) && k < len(rows) {
			return rows[k]
		}
	}
	return nil
}
