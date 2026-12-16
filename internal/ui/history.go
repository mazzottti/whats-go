package ui

import (
	"strings"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// "Carregar mensagens mais antigas do celular": quando a paginação local chegou ao começo
// da conversa, uma pílula no topo (acima da primeira mensagem, no fluxo da lista) pede ao
// celular mais um lote (model.Extras.RequestHistory). O resultado chega por
// model.EvHistoryLoaded; as mensagens novas entram pelo mesmo caminho de "página mais
// antiga" (loadOlder), que preserva a posição de leitura. A pílula tem sempre uma linha
// só, para a altura não mudar entre os estados.

const (
	histIdle = "idle"
	histBusy = "busy"
	histEnd  = "end"
	histErr  = "err"
)

const histSendTimeout = 30 * time.Second // só o envio do pedido; a resposta tem prazo próprio no backend

const (
	histTextIdle = "Carregar mensagens mais antigas do celular"
	histTextBusy = "Carregando do celular…"
	histTextEnd  = "Não há mensagens mais antigas no celular"
)

func (cv *chatView) buildHistBar() {
	cv.histRow = hbox(0, "history-row")
	cv.histRow.SetHAlign(gtk.AlignCenter)
	cv.histBtn = gtk.NewButton()
	cv.histBtn.AddCSSClass("history-pill")
	cv.histBtn.SetFocusOnClick(false)
	in := hbox(8)
	cv.histSpin = gtk.NewSpinner()
	cv.histSpin.SetVisible(false)
	cv.histSpin.SetVAlign(gtk.AlignCenter)
	in.Append(cv.histSpin)
	cv.histLbl = gtk.NewLabel(i18n.T(histTextIdle))
	cv.histLbl.SetEllipsize(pango.EllipsizeEnd)
	cv.histLbl.SetSingleLineMode(true)
	cv.histLbl.SetMaxWidthChars(60)
	in.Append(cv.histLbl)
	cv.histBtn.SetChild(in)
	cv.histBtn.ConnectClicked(cv.requestHistory)
	cv.histRow.Append(cv.histBtn)
	cv.histRow.SetVisible(false)
}

// histState é o estado da pílula para a conversa aberta.
func (cv *chatView) histState() string {
	switch {
	case cv.histBusy[cv.jid]:
		return histBusy
	case cv.histEnd[cv.jid]:
		return histEnd
	case cv.histErr[cv.jid] != "":
		return histErr
	}
	return histIdle
}

// histWanted diz se a pílula cabe agora: início da conversa carregado, ao menos uma
// mensagem local (é a referência do pedido) e backend com o recurso.
func (cv *chatView) histWanted() bool {
	return cv.jid != "" && !cv.hasOlder && len(cv.rows) > 0 && cv.a.ex() != nil
}

// updateHistBar ajusta a pílula ao estado atual e devolve quanto a altura dela mudou
// (px; positivo = cresceu), para quem insere/remove conteúdo acima da leitura compensar.
func (cv *chatView) updateHistBar() float64 {
	width := cv.listWidth()
	old := measureH(cv.histRow, width) // 0 se oculta
	show := cv.histWanted()
	if show {
		st := cv.histState()
		txt, tip := i18n.T(histTextIdle), i18n.T("Pedir ao celular um lote de mensagens anteriores a estas")
		switch st {
		case histBusy:
			txt, tip = i18n.T(histTextBusy), i18n.T("O celular precisa estar ligado e com internet")
		case histEnd:
			txt, tip = i18n.T(histTextEnd), ""
		case histErr:
			txt = i18n.T(cv.histErr[cv.jid]) // o backend avisa a falta de resposta em português
			tip = txt + "\n" + i18n.T("Clique para tentar de novo.")
		}
		cv.histLbl.SetText(txt)
		cv.histBtn.SetTooltipText(tip)
		cv.histBtn.SetSensitive(st == histIdle || st == histErr)
		for _, c := range []string{histIdle, histBusy, histEnd, histErr} {
			if c == st {
				cv.histBtn.AddCSSClass("history-" + c)
			} else {
				cv.histBtn.RemoveCSSClass("history-" + c)
			}
		}
		cv.histSpin.SetVisible(st == histBusy)
		if st == histBusy {
			cv.histSpin.Start()
		} else {
			cv.histSpin.Stop()
		}
	} else {
		cv.histSpin.Stop()
	}
	cv.histRow.SetVisible(show)
	return measureH(cv.histRow, width) - old
}

// requestHistory é o clique na pílula: pede o lote ao celular.
func (cv *chatView) requestHistory() {
	jid, ex := cv.jid, cv.a.ex()
	if jid == "" || ex == nil || cv.histBusy[jid] || cv.histEnd[jid] || !cv.histWanted() {
		return
	}
	cv.histBusy[jid] = true
	delete(cv.histErr, jid)
	cv.updateHistBar()
	a := cv.a
	a.bg.Add(1)
	go func() {
		defer a.bg.Done()
		ctx, cancel := a.opCtx(histSendTimeout)
		err := ex.RequestHistory(ctx, jid, pageSize)
		cancel()
		if err == nil {
			return // o resultado chega por EvHistoryLoaded
		}
		coreglib.IdleAdd(func() {
			delete(cv.histBusy, jid)
			msg := friendlyErr(err)
			if msg != "" {
				msg = strings.ToUpper(msg[:1]) + msg[1:]
			}
			cv.histErr[jid] = msg
			if cv.jid == jid {
				cv.updateHistBar()
			}
		})
	}()
}

// historyLoaded trata o fim de um pedido ao celular (thread principal).
func (cv *chatView) historyLoaded(e model.EvHistoryLoaded) {
	jid := e.ChatJID
	delete(cv.histBusy, jid)
	switch {
	case e.Err != "":
		cv.histErr[jid] = e.Err
	case e.Added == 0:
		cv.histEnd[jid] = true
		delete(cv.histErr, jid)
	default:
		delete(cv.histErr, jid)
	}
	if jid != cv.jid {
		return
	}
	if e.Added > 0 && e.Err == "" && !cv.hasOlder && len(cv.rows) > 0 {
		// há mensagens mais antigas no banco de novo: entram pelo caminho normal de página
		// antiga (insere no topo e preserva a leitura; a pílula some ou volta ao normal)
		cv.hasOlder = true
		if !cv.loading && !cv.queued {
			cv.loadOlder()
		} else {
			cv.maybeLoad() // a carga em andamento termina e confere a posição
		}
		return
	}
	cv.updateHistBar()
}
