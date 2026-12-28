package demo

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"time"

	"whats-go/internal/model"
)

// seeder popula o store com conversas fictícias determinísticas.
type seeder struct {
	b   *Backend
	r   *rand.Rand
	seq int
	now int64
}

func (s *seeder) id() string {
	s.seq++
	return fmt.Sprintf("3EB0DEMO%010X", s.seq)
}

func (s *seeder) msg(chat string, from *person, ts int64, t model.MsgType, text string) *model.Message {
	m := &model.Message{ChatJID: chat, ID: s.id(), TS: ts, Type: t, Text: text}
	if from == nil {
		m.FromMe = true
		m.SenderJID = selfJID
		m.SenderName = "Você"
		m.Status = model.StatusRead
	} else {
		m.SenderJID = from.jid
		m.SenderName = from.name
	}
	return m
}

func (s *seeder) image(m *model.Message, w, h int) {
	m.Type = model.TypeImage
	m.Width, m.Height = w, h
	m.Mime = "image/jpeg"
	m.FileSize = int64(w*h) / 6
	m.Thumb = sceneThumb(w, h, int64(s.seq)*7919)
}

func (s *seeder) voice(m *model.Message, dur int) {
	m.Type = model.TypeVoice
	m.Duration = dur
	m.Mime = "audio/ogg; codecs=opus"
	m.FileSize = int64(dur) * 2000
	m.Waveform = waveform(int64(s.seq))
}

func (s *seeder) doc(m *model.Message, name string, size int64) {
	m.Type = model.TypeDocument
	m.FileName = name
	m.FileSize = size
	switch filepath.Ext(name) {
	case ".pdf":
		m.Mime = "application/pdf"
	case ".xlsx":
		m.Mime = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case ".docx":
		m.Mime = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".zip":
		m.Mime = "application/zip"
	default:
		m.Mime = "application/octet-stream"
	}
}

func extraJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func (s *seeder) run() error {
	st := s.b.st
	s.now = time.Now().Unix()
	// avatares
	avDir := filepath.Join(s.b.mediaDir, "avatars")
	_ = os.MkdirAll(avDir, 0o755)
	for i, p := range people {
		if !p.photo {
			continue
		}
		path := filepath.Join(avDir, fmt.Sprintf("p%02d.jpg", i))
		if err := os.WriteFile(path, avatarImage(96, int64(i+11)), 0o644); err == nil {
			s.b.avatars[p.jid] = path
		}
	}
	gpath := filepath.Join(avDir, "g1.jpg")
	if err := os.WriteFile(gpath, encJPEG(scene(96, 96, 4242, 0), 80), 0o644); err == nil {
		s.b.avatars[groups[0].jid] = gpath
	}

	day := int64(86400)
	type plan struct {
		jid      string
		group    *group
		person   *person
		n        int
		ago      int64 // última mensagem há quantos segundos
		unread   int
		pinned   bool
		muted    int64
		archived bool
		lastMine model.Status
	}
	P := func(i int) *person { return &people[i] }
	G := func(i int) *group { return &groups[i] }
	plans := []plan{
		{group: G(0), n: 0, unread: 4, pinned: true},                                  // conversa longa
		{person: P(0), n: 40, ago: 25 * 60, pinned: true, lastMine: model.StatusRead}, // Mãe
		{person: P(1), n: 30, ago: 9 * 60, unread: 3},                                 // Carla
		{group: G(1), n: 60, ago: 3 * 60, unread: 27, muted: s.now + 8*3600},          // Equipe Dev
		{person: P(2), n: 25, ago: 50 * 60, lastMine: model.StatusDelivered},          // João
		{person: P(3), n: 20, ago: 2 * 3600},                                          // Rafael
		{group: G(3), n: 45, ago: 4 * 3600, unread: 2, muted: -1},                     // Futebol
		{group: G(4), n: 35, ago: 6 * 3600, unread: 1},                                // Viagem
		{person: P(4), n: 15, ago: day + 3600, lastMine: model.StatusRead},            // Beatriz
		{person: P(6), n: 18, ago: day + 5*3600},                                      // Ana Clara
		{person: P(8), n: 12, ago: 2*day + 3600, lastMine: model.StatusSent},          // Juliana
		{person: P(12), n: 22, ago: 2*day + 7200},                                     // Pai
		{person: P(13), n: 10, ago: 3 * day, unread: -1},                              // Vó (marcada não lida)
		{person: P(11), n: 14, ago: 4 * day},                                          // Thiago
		{person: P(21), n: 8, ago: 5 * day, lastMine: model.StatusRead},               // Oficina
		{person: P(5), n: 9, ago: 6 * day},                                            // Lucas
		{person: P(9), n: 7, ago: 9 * day},                                            // Marcos
		{person: P(10), n: 11, ago: 15 * day, lastMine: model.StatusRead},             // Fernanda
		{person: P(18), n: 6, ago: 22 * day},                                          // Larissa
		{person: P(15), n: 5, ago: 40 * day},                                          // Gabriel
		{person: P(7), n: 6, ago: 70 * day},                                           // Pedro Henrique
		{person: P(16), n: 4, ago: 120 * day},                                         // Camila
		{group: G(2), n: 30, ago: 3 * 3600, unread: 5, muted: -1, archived: true},     // Condomínio
		{group: G(5), n: 20, ago: 12 * day, archived: true},                           // Turma
		{person: P(14), n: 6, ago: 30 * day, archived: true},                          // Dentista
	}
	for _, pl := range plans {
		jid, name, isGroup := "", "", false
		var members []*person
		if pl.group != nil {
			jid, name, isGroup = pl.group.jid, pl.group.name, true
			for _, i := range pl.group.members {
				members = append(members, &people[i])
			}
		} else {
			jid, name = pl.person.jid, pl.person.name
			members = []*person{pl.person}
		}
		if err := st.EnsureChat(jid, name, isGroup); err != nil {
			return err
		}
		var ms []*model.Message
		if pl.n == 0 {
			ms = s.longChat(jid, members)
		} else {
			ms = s.smallChat(jid, isGroup, members, pl.n, s.now-pl.ago, pl.unread, pl.lastMine)
		}
		if pl.person == P(11) { // Thiago: visualização única (viewonce.go)
			ms = append(ms, s.viewOnceChat(jid, pl.person, s.now-pl.ago)...)
		}
		if err := st.PutMessages(ms); err != nil {
			return err
		}
		if err := st.RecalcChat(jid); err != nil {
			return err
		}
		if pl.unread != 0 {
			_ = st.SetUnread(jid, pl.unread)
		}
		pin, arch, mute := pl.pinned, pl.archived, pl.muted
		_ = st.SetChatFlags(jid, &pin, &mute, &arch)
		if p, ok := s.b.avatars[jid]; ok {
			_ = st.SetChatAvatar(jid, p)
		}
	}
	// conversa de robustez (dados malformados)
	if err := st.EnsureChat(robustJID, robustName, false); err != nil {
		return err
	}
	if err := st.PutMessages(s.robustChat(robustJID, s.now-3*day-1800)); err != nil {
		return err
	}
	if err := st.RecalcChat(robustJID); err != nil {
		return err
	}
	_ = st.SetChatAvatar(robustJID, missingFile)
	s.b.avatars[robustJID] = missingFile
	s.b.names[robustJID] = robustName
	return nil
}

// smallChat gera uma conversa curta terminando em last.
func (s *seeder) smallChat(jid string, isGroup bool, members []*person, n int, last int64, unread int, lastMine model.Status) []*model.Message {
	r := s.r
	ts := last - int64(n)*int64(30*60+r.Intn(3*3600))
	var ms []*model.Message
	for i := 0; i < n; i++ {
		step := int(last-ts) / (n - i)
		if step < 1 {
			step = 1
		}
		ts += int64(30 + r.Intn(step*2))
		if i == n-1 || ts > last {
			ts = last
		}
		var from *person
		mine := r.Intn(100) < 45
		if unread > 0 && i >= n-unread {
			mine = false
		}
		if lastMine != 0 && i == n-1 {
			mine = true
		}
		if !mine {
			from = members[r.Intn(len(members))]
		}
		m := s.msg(jid, from, ts, model.TypeText, phrases[r.Intn(len(phrases))])
		switch k := r.Intn(100); {
		case k < 8:
			s.image(m, 1280, 960)
			m.Text = ""
		case k < 13:
			s.voice(m, 4+r.Intn(60))
			m.Text = ""
		case k < 15:
			s.doc(m, []string{"Contrato_assinado.pdf", "Planilha_gastos.xlsx", "Fotos_viagem.zip"}[r.Intn(3)], int64(50_000+r.Intn(5_000_000)))
			m.Text = ""
		}
		if m.FromMe && i == n-1 && lastMine != 0 {
			m.Status = lastMine
		}
		ms = append(ms, m)
	}
	if isGroup && len(ms) > 0 {
		ms[0] = s.msg(jid, nil, ms[0].TS-60, model.TypeSystem, "Você entrou usando o link de convite deste grupo")
		ms[0].FromMe = false
		ms[0].SenderJID = ""
	}
	return ms
}

// longChat gera a conversa de mais de 2.000 mensagens cobrindo todos os tipos.
func (s *seeder) longChat(jid string, members []*person) []*model.Message {
	r := s.r
	var ms []*model.Message
	add := func(m *model.Message) *model.Message { ms = append(ms, m); return m }
	pick := func() *person { return members[r.Intn(len(members))] }

	const days = 95
	start := s.now - days*86400
	ts := start
	sys := add(s.msg(jid, nil, ts, model.TypeSystem, "As mensagens e as chamadas são protegidas com a criptografia de ponta a ponta."))
	sys.FromMe, sys.SenderJID = false, ""
	add(s.msg(jid, nil, ts+5, model.TypeSystem, "Você criou o grupo \"Família Andrade ❤️\""))
	ms[1].FromMe, ms[1].SenderJID = false, ""

	// corpo: ~23 mensagens por dia, deixando ontem/hoje para a vitrine.
	for d := 0; d < days-2; d++ {
		dayStart := start + int64(d)*86400 + 7*3600
		n := 14 + r.Intn(18)
		t := dayStart
		for i := 0; i < n; i++ {
			t += int64(30 + r.Intn(2400))
			var from *person
			if r.Intn(100) >= 30 {
				from = pick()
			}
			m := s.msg(jid, from, t, model.TypeText, phrases[r.Intn(len(phrases))])
			switch k := r.Intn(1000); {
			case k < 40:
				s.image(m, []int{1280, 960, 1080}[r.Intn(3)], []int{960, 1280, 1080}[r.Intn(3)])
				if r.Intn(2) == 0 {
					m.Text = ""
				}
			case k < 70:
				s.voice(m, 3+r.Intn(90))
				m.Text = ""
			case k < 80:
				m.Text = longTexts[r.Intn(len(longTexts))]
			case k < 90:
				m.Type = model.TypeSticker
				m.Text = ""
				m.Width, m.Height = 512, 512
				m.Mime = "image/webp"
				m.Thumb = encPNG(stickerImage(96, int64(s.seq)))
			case k < 100 && len(ms) > 5:
				q := ms[len(ms)-1-r.Intn(5)]
				s.quote(m, q)
			case k < 110:
				m.Reactions = []model.Reaction{{SenderJID: pick().jid, Emoji: emojis[r.Intn(len(emojis))]}}
			case k < 115:
				s.doc(m, "Comprovante_pagamento.pdf", int64(80_000+r.Intn(400_000)))
				m.Text = ""
			case k < 118:
				m.Type = model.TypeRevoked
				m.Text = ""
			case k < 122:
				m.Type = model.TypeSystem
				m.Text = "Chamada de voz perdida"
				m.FromMe = false
			}
			add(m)
		}
		ts = t
	}

	// vitrine: ontem e hoje, com todos os tipos.
	y := s.now - 86400 - 6*3600
	if y < ts {
		y = ts + 60
	}
	at := func(min int) int64 { return y + int64(min)*60 }
	mae, pai, vo, carla, joao, ana := &people[0], &people[12], &people[13], &people[1], &people[2], &people[6]

	add(s.msg(jid, carla, at(0), model.TypeSystem, "Carla Mendes adicionou Ana Clara")).FromMe = false
	long := add(s.msg(jid, mae, at(2), model.TypeText, longTexts[0]))
	long.Reactions = []model.Reaction{{SenderJID: pai.jid, Emoji: "❤️"}, {SenderJID: carla.jid, Emoji: "❤️"}, {SenderJID: selfJID, Emoji: "👍"}}
	img := add(s.msg(jid, pai, at(5), model.TypeText, "Olha a vista daqui de cima! 🏔️"))
	s.image(img, 1280, 960)
	img.Reactions = []model.Reaction{{SenderJID: vo.jid, Emoji: "😮"}}
	add(s.msg(jid, nil, at(7), model.TypeText, "Achei essa pousada pra gente ir no feriado: https://www.example.com/pousada-serra-azul — o que acham?"))
	vid := add(s.msg(jid, carla, at(9), model.TypeVideo, "Ensaio da apresentação da Lili 💃"))
	vid.Width, vid.Height, vid.Duration, vid.Mime, vid.FileSize = 1280, 720, 34, "video/mp4", 6_400_000
	vid.Thumb = sceneThumb(1280, 720, 999)
	g := add(s.msg(jid, joao, at(10), model.TypeGIF, ""))
	g.Width, g.Height, g.Duration, g.Mime, g.FileSize = 480, 270, 3, "video/mp4", 420_000
	g.Thumb = sceneThumb(480, 270, 555)
	v1 := add(s.msg(jid, vo, at(12), model.TypeVoice, ""))
	s.voice(v1, 47)
	add(s.msg(jid, ana, at(14), model.TypeText, "Oiii família! 🥰🥰"))
	stk := add(s.msg(jid, ana, at(14), model.TypeSticker, ""))
	stk.Width, stk.Height, stk.Mime = 512, 512, "image/webp"
	stk.Thumb = encPNG(stickerImage(96, 77))
	stk.Starred = true
	// figurinhas animadas (animated.go): WebP e Lottie, com e sem som
	for k, ex := range []string{exAnimated, exAnimatedSound, exLottie, exLottieSound} {
		as := add(s.msg(jid, []*person{ana, joao, carla, vo}[k], at(14), model.TypeSticker, ""))
		as.Width, as.Height, as.Mime, as.Extra = 512, 512, "image/webp", ex
		if strings.Contains(ex, "lottie") {
			as.Mime = "application/was"
		}
		as.Thumb = encPNG(stickerImage(96, int64(500+k)))
	}

	y = s.now - 5*3600
	doc := add(s.msg(jid, nil, at(0), model.TypeDocument, ""))
	s.doc(doc, "Orçamento_Reforma_Cozinha.pdf", 2_457_600)
	loc := add(s.msg(jid, pai, at(3), model.TypeLocation, ""))
	loc.Extra = extraJSON(map[string]any{"lat": -23.5614, "lng": -46.6559, "name": "Restaurante Maré Alta", "address": "Av. Paulista, 1578 - Bela Vista, São Paulo - SP"})
	loc.Thumb = encJPEG(mapImage(96, 96, 3), 60)
	ct := add(s.msg(jid, mae, at(5), model.TypeContact, ""))
	ct.Extra = extraJSON(map[string]any{"contacts": []map[string]string{{"name": "Dr. Ricardo Alves (dentista)", "vcard": "BEGIN:VCARD\nVERSION:3.0\nFN:Dr. Ricardo Alves\nTEL;type=CELL:+55 11 98765-0015\nEND:VCARD"}}})
	hid := add(s.msg(jid, mae, at(6), model.TypeText, "@99887766554433 confirma o horário?"))
	hid.Mentions = []string{hiddenJID}
	inv := add(s.msg(jid, mae, at(7), model.TypeText, "Convite para o grupo “Clube do Livro 📚”\nVem ler com a gente"))
	inv.Extra = extraJSON(map[string]any{"invite": map[string]any{"group": "120363777000000001@g.us", "code": "ConviteDoClubeDoLivro01",
		"name": "Clube do Livro 📚", "caption": "Vem ler com a gente"}})
	poll := add(s.msg(jid, carla, at(8), model.TypePoll, "Onde vamos almoçar no domingo?"))
	poll.Extra = extraJSON(map[string]any{"max": 1, "options": []map[string]any{
		{"name": "Casa da vó 🏡", "voters": []string{mae.jid, vo.jid, pai.jid}},
		{"name": "Churrascaria", "voters": []string{joao.jid}},
		{"name": "Pizzaria do bairro", "voters": []string{}},
	}})
	add(s.msg(jid, joao, at(10), model.TypeRevoked, ""))
	ed := add(s.msg(jid, nil, at(12), model.TypeText, "Chego às 13h30 então"))
	ed.Edited = true
	fw := add(s.msg(jid, mae, at(15), model.TypeText, "⚡ Dicas para economizar energia: desligue aparelhos da tomada, prefira lâmpadas LED e use a máquina de lavar com carga cheia."))
	fw.Forwarded = true
	q := add(s.msg(jid, nil, at(17), model.TypeText, "Eu levo o refrigerante também! 🥤"))
	s.quote(q, long)
	mn := add(s.msg(jid, carla, at(20), model.TypeText, "@5511987650013 você vai buscar a vó? E @5511999990000 leva as cadeiras de praia"))
	mn.Mentions = []string{pai.jid, selfJID}
	add(s.msg(jid, joao, at(22), model.TypeText, "Lembrem: *domingo* às _13h_, não ~12h~ 😅\nEndereço: ```Rua das Flores, 123```"))
	add(s.msg(jid, vo, at(23), model.TypeText, "😂😂😂"))
	add(s.msg(jid, nil, at(24), model.TypeText, "❤️")).Status = model.StatusRead
	lc := add(s.msg(jid, mae, at(25), model.TypeImage, "@5511999990000 boa tarde! Ainda não foi identificada em sistema a liberação dos hosts para configuração de e-mail, pode conferir?"))
	s.image(lc, 1280, 800)
	lc.Mentions = []string{selfJID}
	ld := add(s.msg(jid, pai, at(26), model.TypeDocument, "Segue o orçamento atualizado com os valores que combinamos na reunião de ontem, me avisa se estiver tudo certo."))
	s.doc(ld, "Orçamento.pdf", 1_200_000)
	// texto sem espaços: tem de quebrar dentro da largura máxima do balão
	add(s.msg(jid, mae, at(27), model.TypeText, strings.Repeat("a", 400)))
	add(s.msg(jid, nil, at(28), model.TypeText, strings.Repeat("kkkkkkkkk", 30))).Status = model.StatusRead
	au := add(s.msg(jid, pai, at(30), model.TypeAudio, ""))
	au.Duration, au.FileName, au.Mime, au.FileSize = 215, "Música do casamento.mp3", "audio/mpeg", 5_100_000
	// áudio de voz encaminhado: chega como arquivo de áudio (sem a marca de voz)
	fa := add(s.msg(jid, mae, at(31), model.TypeAudio, ""))
	fa.Duration, fa.Mime, fa.FileSize, fa.Forwarded = 14, "audio/ogg; codecs=opus", 31_000, true
	vme := add(s.msg(jid, nil, at(33), model.TypeVoice, ""))
	s.voice(vme, 21)
	vme.Status = model.StatusPlayed
	vme.Transcript = transcripts[2]
	pic := add(s.msg(jid, nil, at(35), model.TypeImage, "A mesa ficou linda 😍"))
	s.image(pic, 960, 1280)
	pic.Starred = true
	pic.Status = model.StatusRead
	add(s.msg(jid, nil, at(36), model.TypeText, "Mandei as fotos no álbum também")).Status = model.StatusDelivered
	un := add(s.msg(jid, pai, at(40), model.TypeUnsupported, ""))
	un.Text = ""
	sq := add(s.msg(jid, mae, at(42), model.TypeText, "Que lindo, filho! ❤️"))
	s.quote(sq, pic)
	sq.Starred = true
	// álbuns: 4 fotos recebidas em lote (agrupam), 3 fotos de outra pessoa (não agrupam)
	// e 6 fotos enviadas (agrupam com "+3" na quarta célula)
	dims := [][2]int{{1280, 960}, {960, 1280}, {1080, 1080}, {1280, 720}, {960, 1280}, {1280, 960}}
	for k := 0; k < 4; k++ {
		p := add(s.msg(jid, pai, at(43)+int64(k*2), model.TypeImage, ""))
		s.image(p, dims[k][0], dims[k][1])
		switch k {
		case 1:
			p.Reactions = []model.Reaction{{SenderJID: mae.jid, Emoji: "❤️"}}
		case 2:
			p.Reactions = []model.Reaction{{SenderJID: vo.jid, Emoji: "😍"}, {SenderJID: carla.jid, Emoji: "❤️"}}
		}
	}
	for k := 0; k < 3; k++ {
		p := add(s.msg(jid, carla, at(43)+int64(40+k*3), model.TypeImage, ""))
		s.image(p, dims[k+2][0], dims[k+2][1])
	}
	for k := 0; k < 6; k++ {
		p := add(s.msg(jid, nil, at(44)+int64(k*2), model.TypeImage, ""))
		s.image(p, dims[(k+1)%len(dims)][0], dims[(k+1)%len(dims)][1])
		p.Status = model.StatusRead
	}
	add(s.msg(jid, nil, at(45), model.TypeText, "Saindo de casa agora")).Status = model.StatusSent
	add(s.msg(jid, nil, at(46), model.TypeText, "Mensagem que falhou ao enviar")).Status = model.StatusError
	add(s.msg(jid, nil, at(47), model.TypeText, "Enviando…")).Status = model.StatusPending
	for i, t := range []string{"Já tô aqui!", "Cadê vocês?", "Vou pedir as bebidas", "Chegaram 🎉"} {
		add(s.msg(jid, []*person{pai, carla, vo, mae}[i], at(50+i), model.TypeText, t))
	}
	return ms
}

func (s *seeder) quote(m, q *model.Message) {
	m.QuotedID = q.ID
	m.QuotedSender = q.SenderJID
	m.QuotedPreview = previewOf(q)
}

// previewOf resume a mensagem para citação.
func previewOf(m *model.Message) string {
	switch m.Type {
	case model.TypeImage:
		return orDefault(m.Text, "📷 Foto")
	case model.TypeVideo:
		return orDefault(m.Text, "🎥 Vídeo")
	case model.TypeGIF:
		return "GIF"
	case model.TypeVoice:
		return "🎤 Mensagem de voz"
	case model.TypeAudio:
		return "🎵 Áudio"
	case model.TypeDocument:
		return "📄 " + m.FileName
	case model.TypeSticker:
		return "Figurinha"
	case model.TypeLocation:
		return "📍 Localização"
	case model.TypeContact:
		return "👤 Contato"
	case model.TypePoll:
		return "📊 " + m.Text
	case model.TypeEvent:
		return "Evento: " + m.Text
	}
	return m.Text
}

func orDefault(s, d string) string {
	if s != "" {
		return s
	}
	return d
}
