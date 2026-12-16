package ui

import (
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/model"
)

// stickers confere o seletor de emojis e figurinhas: abas no pé, categorias (primeira
// abertura, troca, contagens, estados vazios), carregamento só do visível e ao rolar, as
// figurinhas que o celular reenvia depois (e as que não chegam, com a linha e o botão),
// favoritar/remover pelo menu, envio (com citação), reabrir na última categoria e a
// liberação ao fechar.
func (t *uiTest) stickers() {
	a := t.a
	cv := a.chat
	c := cv.composer
	sb, _ := a.be.(model.Stickers)
	chat := stFamilia // a Família ainda existe a esta altura (a Carla é apagada nos extras)
	pk := func() *stickerPicker { return c.picker }
	ready := func(cat string) func() bool {
		return func() bool { p := c.picker; return p != nil && p.ready && !p.loading && p.cat == cat }
	}
	// assentado: nada mais a carregar na janela visível
	settled := func() bool {
		p := c.picker
		return p != nil && p.ready && p.refT == 0 && p.timer == 0 && p.inflow == 0 && len(p.fetchQ) == 0
	}
	key := func(i int) string { return fmt.Sprintf("demo-fav-%d", i) }

	t.open(chat, nil)
	t.do("figurinhas: botão abre a aba Emojis", func() {
		c.pickerTab, c.stickerCat, c.stkMiss = tabEmoji, "", nil
		c.emojiBtn.Activate()
	})
	t.wait("figurinhas: seletor de emoji não abriu", 2000, func() bool {
		return c.emojiPop != nil && c.emojiPop.Visible()
	})
	t.do("figurinhas: abas no pé do seletor de emoji", func() {
		box, _ := c.emojiPop.Child().(*gtk.Box)
		t.ok(box != nil && box.LastChild() != nil && gtk.BaseWidget(box.LastChild()).HasCSSClass("picker-tabs"),
			"figurinhas: abas fora do pé no seletor de emoji")
		if b := c.emojiTabs[tabStickers]; b != nil {
			b.Activate()
		} else {
			t.ok(false, "figurinhas: aba Figurinhas ausente no seletor de emoji")
		}
	})
	t.wait("figurinhas: aba Figurinhas não abriu", 3000, func() bool {
		return c.emojiPop == nil && ready(catRecent)()
	})
	t.do("figurinhas: primeira abertura em Recentes", func() {
		p := pk()
		t.ok(len(p.items) > 0, "figurinhas: Recentes vazia no demo")
		t.ok(p.count.Text() == fmt.Sprint(len(p.items)), "figurinhas: contagem de Recentes: "+p.count.Text())
		t.ok(p.title.Text() == "Recentes", "figurinhas: título "+p.title.Text())
		t.ok(p.catBtns[catRecent].HasCSSClass("active") && !p.catBtns[catFav].HasCSSClass("active"),
			"figurinhas: ícone ativo errado")
		for _, ct := range stickerCats {
			b := p.catBtns[ct.id]
			t.ok(b != nil && b.TooltipText() == ct.title, "figurinhas: ícone sem dica: "+ct.title)
		}
		box, _ := p.pop.Child().(*gtk.Box)
		t.ok(box != nil && gtk.BaseWidget(box.LastChild()).HasCSSClass("picker-tabs"), "figurinhas: abas fora do pé")
		seen := map[string]bool{}
		for _, it := range p.items {
			t.ok(!seen[it.s.Key], "figurinhas: recente repetida "+it.s.Key)
			seen[it.s.Key] = true
		}
		t.ok(p.model.NItems() == uint(len(p.shown)), "figurinhas: modelo fora de ordem")
		// sem recentes, a primeira abertura cai em Favoritas
		p.auto = true
		p.build(nil, nil)
	})

	// favoritas: todas (sem teto), as de link vencido fora da grade
	t.wait("figurinhas: sem recentes não abriu em Favoritas", 3000, func() bool {
		return ready(catFav)() && len(c.picker.items) > 0
	})
	t.do("figurinhas: favoritas sem teto", func() {
		p := pk()
		t.ok(len(p.items) == 130, fmt.Sprintf("figurinhas: %d favoritas (o demo tem 130)", len(p.items)))
		t.ok(p.count.Text() == "130", "figurinhas: contagem das favoritas: "+p.count.Text())
		t.ok(c.stickerCat == catFav, "figurinhas: categoria não lembrada")
	})
	t.wait("figurinhas: as 6 que o celular reenvia não entraram na grade", 10000, func() bool {
		p := pk()
		if p == nil {
			return false
		}
		n, asking := p.missing()
		if n != 3 || asking {
			return false
		}
		for i := 20; i < 26; i++ {
			if it := p.byKey[key(i)]; it == nil || it.hidden || !it.file {
				return false
			}
		}
		return true
	})
	t.do("figurinhas: as 3 que não chegam, com a linha e o botão", func() {
		p := pk()
		t.ok(p.missMax > 3, fmt.Sprintf("figurinhas: a linha nunca contou as pedidas (%d)", p.missMax))
		for i := 26; i < 29; i++ {
			t.ok(p.byKey[key(i)].hidden, "figurinhas: figurinha que não chegou ocupa célula: "+key(i))
		}
		t.ok(p.missBox.Visible() && p.missLbl.Text() == "3 ainda não chegaram do celular",
			"figurinhas: linha das que faltam: "+p.missLbl.Text())
		t.ok(p.missBtn.Visible() && !p.missAsk.Visible(), "figurinhas: botão Tentar de novo ausente")
		t.ok(p.model.NItems() == 127, fmt.Sprintf("figurinhas: %d células para 127 figurinhas", p.model.NItems()))
	})
	t.wait("figurinhas: carregamento não assentou", 8000, settled)
	t.do("figurinhas: só o visível (mais uma página) carregado", func() {
		p := pk()
		bound, loaded := 0, 0
		for _, cl := range p.cells {
			if cl.it != nil {
				bound++
			}
			if cl.loaded {
				loaded++
			}
		}
		var at []int
		for _, cl := range p.cells {
			if cl.loaded {
				at = append(at, int(cl.li.Position()))
			}
		}
		fmt.Printf("[ui] figurinhas: %d células criadas, %d ligadas, %d com imagem, %d downloads, %d decodificadas, visíveis %d–%d, com imagem %v\n",
			p.setups, bound, loaded, p.fetches, p.decoded, p.lo, p.hi, at)
		t.ok(loaded >= 15 && loaded <= 75, fmt.Sprintf("figurinhas: %d miniaturas carregadas", loaded))
		far := p.byKey[key(129)]
		t.ok(far.cell == nil || !far.cell.loaded, "figurinhas: a última favorita carregou sem rolar")
		t.ok(!far.file && !far.fetching, "figurinhas: a última favorita foi baixada sem rolar")
		t.ok(p.fetches < 70, fmt.Sprintf("figurinhas: %d downloads sem rolar", p.fetches))
		// o GridView mantém até ~30 fileiras de células (5 × 30), nunca uma por figurinha
		t.ok(p.setups <= 160, fmt.Sprintf("figurinhas: %d células criadas para 127", p.setups))
		// miniaturas pequenas
		for _, cl := range p.cells {
			if pt := cl.pic.Paintable(); pt != nil && (pt.IntrinsicWidth() > 2*stickerSide || pt.IntrinsicHeight() > 2*stickerSide) {
				t.ok(false, fmt.Sprintf("figurinhas: miniatura de %dx%d", pt.IntrinsicWidth(), pt.IntrinsicHeight()))
				break
			}
		}
		t.checkLayout(p.grid.StateFlags()&gtk.StateFlagFocusWithin != 0, "figurinhas: grade sem o foco do teclado")
	})

	// tentar de novo: "Pedindo ao celular…" e, sem resposta boa, de volta ao botão
	t.do("figurinhas: Tentar de novo", func() { pk().missBtn.Activate() })
	t.wait("figurinhas: sem \"Pedindo ao celular…\"", 1000, func() bool {
		p := pk()
		return p.missAsk.Visible() && !p.missBtn.Visible()
	})
	t.wait("figurinhas: linha não voltou ao botão", 4000, func() bool {
		p := pk()
		n, asking := p.missing()
		return n == 3 && !asking && p.missBtn.Visible() && p.missLbl.Text() == "3 ainda não chegaram do celular"
	})

	// rolar até o fim: o fim carrega, o topo solta
	var top *pickerItem
	t.do("figurinhas: rolar até o fim", func() {
		p := pk()
		top = p.byKey[key(0)]
		adj := p.scroll.VAdjustment()
		adj.SetValue(adj.Upper())
	})
	t.wait("figurinhas: o fim da lista não carregou", 15000, func() bool {
		it := pk().byKey[key(129)]
		return it.cell != nil && it.cell.loaded && it.cell.full && settled()
	})
	t.do("figurinhas: o topo soltou as miniaturas", func() {
		p := pk()
		t.ok(top.cell == nil || !top.cell.loaded, "figurinhas: a primeira favorita continua carregada no fim da lista")
		loaded := 0
		for _, cl := range p.cells {
			if cl.loaded {
				loaded++
			}
		}
		t.ok(loaded <= 75, fmt.Sprintf("figurinhas: %d miniaturas carregadas no fim", loaded))
	})
	// chega uma do celular no meio: entra no lugar sem refazer a grade nem perder a rolagem
	var val float64
	var tear int
	t.do("figurinhas: chegada do celular com a lista rolada", func() {
		p := pk()
		val, tear = p.scroll.VAdjustment().Value(), p.teardowns
		t.h.Inject(model.EvStickerFiles{Ready: map[string]string{key(27): p.byKey[key(1)].s.Path}})
	})
	t.wait("figurinhas: a que chegou não entrou na grade", 2000, func() bool {
		p := pk()
		return p.model.NItems() == 128 && !p.byKey[key(27)].hidden
	})
	t.do("figurinhas: chegada sem refazer a grade", func() {
		p := pk()
		t.ok(len(p.shown) > 26 && p.shown[26] == key(27), "figurinhas: a que chegou fora do lugar")
		t.ok(p.scroll.VAdjustment().Value() >= val-1, fmt.Sprintf("figurinhas: rolagem perdida (%.0f → %.0f)", val, p.scroll.VAdjustment().Value()))
		t.ok(p.teardowns-tear < 10, fmt.Sprintf("figurinhas: grade refeita (%d células descartadas)", p.teardowns-tear))
		t.ok(p.missLbl.Text() == "2 ainda não chegaram do celular", "figurinhas: linha depois da chegada: "+p.missLbl.Text())
	})

	// categorias: troca solta a anterior
	var prev []*pickerItem
	t.do("figurinhas: Mais usadas", func() {
		prev = pk().items
		pk().catBtns[catTop].Activate()
	})
	t.wait("figurinhas: Mais usadas não abriu", 3000, ready(catTop))
	t.do("figurinhas: Mais usadas na ordem de uso", func() {
		p := pk()
		t.ok(p.title.Text() == "Mais usadas" && p.count.Text() == fmt.Sprint(len(p.items)), "figurinhas: cabeçalho de Mais usadas")
		t.ok(p.catBtns[catTop].HasCSSClass("active") && !p.catBtns[catFav].HasCSSClass("active"), "figurinhas: ícone ativo em Mais usadas")
		for i := 1; i < len(p.items); i++ {
			if p.items[i].s.Uses > p.items[i-1].s.Uses {
				t.ok(false, "figurinhas: Mais usadas fora de ordem")
				break
			}
		}
		for _, it := range prev {
			if it.cell != nil {
				t.ok(false, "figurinhas: a categoria anterior não foi solta")
				break
			}
		}
		prev = nil
		t.ok(!p.missBox.Visible() || strings.Contains(p.missLbl.Text(), "chegaram"), "figurinhas: linha de outra categoria")
	})
	t.do("figurinhas: Recebidas", func() { pk().setCat(catRecv) })
	t.wait("figurinhas: Recebidas não abriu", 3000, ready(catRecv))
	t.wait("figurinhas: Recebidas não assentou", 6000, settled)

	// menu do botão direito
	var mchat, mid string
	t.do("figurinhas: Adicionar às favoritas pelo seletor", func() {
		p := pk()
		for _, it := range p.items {
			if it.s.ChatJID != "" && !it.hidden && !sb.IsFavoriteSticker(it.s.ChatJID, it.s.MsgID) {
				mchat, mid = it.s.ChatJID, it.s.MsgID
				t.run(p.menuFor(it), "Adicionar às figurinhas favoritas")
				return
			}
		}
		t.ok(false, "figurinhas: nenhuma recebida para favoritar")
	})
	t.wait("figurinhas: favorita do seletor não gravada", 2500, func() bool { return sb.IsFavoriteSticker(mchat, mid) })
	t.toastHas("figurinhas: aviso de favorita", 1500, "Figurinha adicionada às favoritas")
	t.do("figurinhas: Remover das favoritas pelo seletor (mensagem)", func() {
		p := pk()
		for _, it := range p.items {
			if it.s.ChatJID == mchat && it.s.MsgID == mid {
				t.run(p.menuFor(it), "Remover das figurinhas favoritas")
				return
			}
		}
		t.ok(false, "figurinhas: a favoritada sumiu de Recebidas")
	})
	t.wait("figurinhas: favorita do seletor não removida", 2500, func() bool { return !sb.IsFavoriteSticker(mchat, mid) })
	t.do("figurinhas: sem mensagem nem favorita, sem menu", func() { pk().setCat(catRecent) })
	t.wait("figurinhas: Recentes não abriu", 3000, ready(catRecent))
	t.do("", func() {
		p := pk()
		for _, it := range p.items {
			if it.s.ChatJID == "" && strings.HasPrefix(it.s.Key, "demo-rec-") {
				t.ok(p.menuFor(it) == nil, "figurinhas: menu numa figurinha sem mensagem nem favorita")
				return
			}
		}
		t.ok(false, "figurinhas: nenhuma recente só do celular no demo")
	})
	var nFav int
	var removed string
	t.do("figurinhas: Remover favorita pela chave", func() { pk().setCat(catFav) })
	t.wait("figurinhas: Favoritas não abriu", 3000, ready(catFav))
	t.do("", func() {
		p := pk()
		nFav = len(p.items)
		removed = p.items[0].s.Key
		t.run(p.menuFor(p.items[0]), "Remover das figurinhas favoritas")
	})
	t.wait("figurinhas: remover pelo seletor não funcionou", 3000, func() bool {
		p := pk()
		return p != nil && p.ready && !p.loading && len(p.items) == nFav-1 && p.byKey[removed] == nil &&
			p.count.Text() == fmt.Sprint(nFav-1)
	})
	t.toastHas("figurinhas: aviso de remoção", 1500, "Figurinha removida das favoritas")
	t.noError("menu das figurinhas")
	t.do("", func() { nFav-- })

	// estados vazios
	for _, ct := range stickerCats {
		ct := ct
		t.do("figurinhas: estado vazio de "+ct.title, func() { pk().setCat(ct.id) })
		t.wait("figurinhas: "+ct.title+" não abriu", 3000, ready(ct.id))
		t.do("", func() {
			p := pk()
			p.build(nil, nil)
			t.ok(p.stack.VisibleChildName() == "empty" && p.emptyT.Text() == ct.empty && p.emptyX.Text() == ct.emptyText,
				"figurinhas: estado vazio de "+ct.title)
			t.ok(p.model.NItems() == 0 && !p.missBox.Visible(), "figurinhas: grade ou linha no estado vazio")
		})
	}
	t.do("", func() { pk().setCat(catFav) })
	t.wait("figurinhas: Favoritas não voltou", 3000, func() bool { return ready(catFav)() && len(c.picker.items) == nFav })

	// enviar uma favorita
	var before model.Cursor
	var id string
	t.do("figurinhas: enviar uma favorita", func() {
		if m := t.last(chat); m != nil {
			before = model.Cursor{TS: m.TS, Seq: m.Seq}
		}
		p := pk()
		p.grid.Emit("activate", uint(0)) // como clique ou Enter na primeira célula
	})
	t.wait("figurinhas: favorita não foi enviada", 3000, func() bool {
		m := t.last(chat)
		return m != nil && m.FromMe && m.Type == model.TypeSticker && fileExists(m.MediaPath) && cv.byID[m.ID] != nil
	})
	t.wait("figurinhas: seletor não fechou depois do envio", 2000, func() bool { return c.picker == nil })
	t.do("figurinhas: uma mensagem só", func() {
		ms, _ := a.st.MessagesAfter(chat, before, 10)
		t.ok(len(ms) == 1, fmt.Sprintf("figurinhas: %d mensagens novas", len(ms)))
	})
	t.noError("enviar figurinha")

	// reabre na última categoria; enviar uma recente respondendo a uma mensagem
	t.do("figurinhas: reabrir na última categoria", func() {
		r := t.lastIn()
		if r == nil {
			t.ok(false, "figurinhas: sem mensagem recebida para citar")
			return
		}
		id = r.m.ID
		c.setReply(&r.m)
		c.emojiBtn.Activate() // lembra a última aba (Figurinhas) e a categoria (Favoritas)
	})
	t.wait("figurinhas: reabrir não lembrou Favoritas", 3000, ready(catFav))
	t.do("", func() {
		t.ok(pk().catBtns[catFav].HasCSSClass("active"), "figurinhas: ícone de Favoritas inativo ao reabrir")
		pk().setCat(catRecent)
	})
	t.wait("figurinhas: Recentes não abriu", 3000, func() bool { return ready(catRecent)() && len(c.picker.shown) > 0 })
	t.do("", func() { p := pk(); p.choose(p.byKey[p.shown[0]]) })
	t.wait("figurinhas: recente sem citação", 3000, func() bool {
		m := t.last(chat)
		return m != nil && m.FromMe && m.Type == model.TypeSticker && m.QuotedID == id
	})
	t.do("figurinhas: citação fechada depois do envio", func() { t.ok(c.replyTo == nil, "figurinhas: barra de resposta ficou aberta") })
	t.noError("enviar figurinha citando")

	// favoritar / desfavoritar pelo menu da mensagem
	t.wait("figurinhas: figurinha enviada não apareceu na conversa", 2000, func() bool {
		m := t.last(chat)
		return m != nil && cv.byID[m.ID] != nil
	})
	t.do("figurinhas: Adicionar às figurinhas favoritas", func() {
		m := t.last(chat)
		id = m.ID
		items := cv.messageActions(m, "")
		t.ok(action(items, "Remover das figurinhas favoritas") == nil, "figurinhas: recente já aparecia como favorita")
		t.run(items, "Adicionar às figurinhas favoritas")
	})
	t.wait("figurinhas: favorita não gravada", 2500, func() bool { return sb.IsFavoriteSticker(chat, id) })
	t.toastHas("figurinhas: aviso de favorita", 1500, "Figurinha adicionada às favoritas")
	t.do("figurinhas: favorita aparece no seletor", func() {
		c.stickerCat = catFav
		c.openStickers()
	})
	t.wait("figurinhas: favorita nova não apareceu no seletor", 3000, func() bool {
		return ready(catFav)() && len(c.picker.items) == nFav+1
	})
	t.do("figurinhas: Remover das figurinhas favoritas (menu da mensagem)", func() {
		t.run(cv.messageActions(t.msg(chat, id), ""), "Remover das figurinhas favoritas")
	})
	t.wait("figurinhas: favorita não removida", 2500, func() bool { return !sb.IsFavoriteSticker(chat, id) })
	t.wait("figurinhas: seletor aberto não atualizou (EvStickers)", 3000, func() bool {
		return ready(catFav)() && len(c.picker.items) == nFav
	})
	t.noError("favoritar figurinha")

	// fechar libera tudo
	var old *stickerPicker
	var alive int
	t.do("figurinhas: fechar libera", func() {
		old = c.picker
		alive = aliveCount()
		watchAlive(old.grid)
		for _, cl := range old.cells {
			watchAlive(cl.box)
		}
		c.closePickers()
	})
	t.wait("figurinhas: seletor não foi liberado ao fechar", 2000, func() bool {
		return c.picker == nil && old != nil && old.closed && old.items == nil && old.cells == nil && old.timer == 0 && old.refT == 0
	})
	t.wait("figurinhas: grade ou células não destruídas pelo GTK", 6000, func() bool { return aliveCount() <= alive })
	t.do("figurinhas: células descartadas", func() {
		t.ok(old.setups == old.teardowns+old.dropped, fmt.Sprintf("figurinhas: %d células criadas, %d descartadas", old.setups, old.teardowns+old.dropped))
		old = nil
		c.openStickers()
	})
	t.wait("figurinhas: seletor não reabriu", 2000, func() bool { return c.picker != nil && c.picker.ready })
	t.do("figurinhas: trocar de conversa fecha o seletor", func() { a.openChat(stEquipe, nil) })
	t.wait("figurinhas: seletor continuou aberto em outra conversa", 2500, func() bool { return c.picker == nil })
	if os.Getenv("WM_STICKER_MEM") != "" {
		t.stickerMem()
	}
	t.add(50, func() { runtime.GC() })
}

// stickerMem mede o RSS abrindo e fechando o seletor 100 vezes (alternando as categorias) e
// rolando as favoritas até o fim. Só com WM_STICKER_MEM=1 (demora ~1 min).
func (t *uiTest) stickerMem() {
	c := t.a.chat.composer
	t.open(stFamilia, nil)
	t.add(500, func() { t.report("figurinhas: memória antes") })
	for i := 0; i < 100; i++ {
		cat := stickerCats[i%len(stickerCats)].id
		t.add(30, func() {
			c.stickerCat = cat
			c.openStickers()
		})
		t.loop(40, 100, func() bool {
			p := c.picker
			return p != nil && p.ready && p.refT == 0 && p.timer == 0 && p.inflow == 0
		})
		t.add(30, func() { c.closePickers() })
		if (i+1)%25 == 0 {
			n := i + 1
			t.add(800, func() { t.report(fmt.Sprintf("figurinhas: aberto/fechado %d vezes", n)) })
		}
	}
	t.add(30, func() {
		c.stickerCat = catFav
		c.openStickers()
	})
	t.loop(40, 100, func() bool { p := c.picker; return p != nil && p.ready })
	t.loop(150, 200, func() bool {
		p := c.picker
		if p == nil {
			return true
		}
		adj := p.scroll.VAdjustment()
		if adj.Value()+adj.PageSize() >= adj.Upper()-1 {
			return p.inflow == 0 && len(p.fetchQ) == 0 && p.timer == 0
		}
		adj.SetValue(adj.Value() + adj.PageSize()/2)
		return false
	})
	t.add(300, func() { t.report("figurinhas: favoritas roladas até o fim") })
	t.add(30, func() { c.closePickers() })
	t.add(1000, func() { t.report("figurinhas: memória depois") })
}
