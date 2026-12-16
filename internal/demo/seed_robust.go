package demo

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"strings"

	"whats-go/internal/model"
)

// Conversa de robustez: campos vazios, JSON inválido em Extra, miniatura corrompida,
// mídia inexistente, texto enorme, nome enorme e emojis compostos. Serve para conferir
// que a interface não entra em pânico nem quebra o layout.

const robustJID = "5511900000099@s.whatsapp.net"

// RobustJID é o JID da conversa de robustez do demo (para o autoteste).
const RobustJID = robustJID

var robustName = "Testes de robustez 🧪 com um nome de contato absurdamente comprido que não cabe em lugar nenhum da tela " +
	"👨‍👩‍👧‍👦🏳️‍🌈🇧🇷 — Fulano de Tal da Silva Sauro Pereira Albuquerque Bragança e Orleans"

const missingFile = "/nonexistent/whatsmazz/arquivo-que-nao-existe.jpg"

// bombPNG é um PNG minúsculo que declara 60000×60000 pixels (decodificar sem checar
// as dimensões alocaria ~14 GB).
func bombPNG() []byte {
	b := encPNG(image.NewNRGBA(image.Rect(0, 0, 1, 1)))
	// IHDR começa no byte 8: tamanho(4) "IHDR"(4) largura(4) altura(4) ...
	binary.BigEndian.PutUint32(b[16:], 60000)
	binary.BigEndian.PutUint32(b[20:], 60000)
	crc := crc32.ChecksumIEEE(b[12:29])
	binary.BigEndian.PutUint32(b[29:], crc)
	return b
}

func hugeText() string {
	var sb strings.Builder
	words := strings.Fields(longTexts[0] + " " + longTexts[1])
	for i := 0; sb.Len() < 10000; i++ {
		sb.WriteString(words[i%len(words)])
		if i%37 == 36 {
			sb.WriteString("\n\n")
		} else {
			sb.WriteByte(' ')
		}
	}
	return sb.String()[:10000]
}

func (s *seeder) robustChat(jid string, last int64) []*model.Message {
	p := &person{jid: jid, name: robustName}
	var ms []*model.Message
	ts := last - 3600
	add := func(from *person, t model.MsgType, text string) *model.Message {
		ts += 30
		m := s.msg(jid, from, ts, t, text)
		ms = append(ms, m)
		return m
	}
	add(p, model.TypeText, "")
	add(p, model.TypeText, hugeText())
	add(nil, model.TypeText, "Emojis compostos: 👨‍👩‍👧‍👦 🏳️‍🌈 🇧🇷 👍🏽 🧑🏿‍💻 ❤️‍🔥 🫶🏾 e um texto <b>que não é negrito</b> & *este sim*")
	add(p, model.TypeText, "👨‍👩‍👧‍👦🏳️‍🌈🇧🇷")
	add(p, model.TypeText, strings.Repeat("palavrasemespaconenhumquenaoquebra", 40))
	lk := add(p, model.TypeText, "Olha essa matéria: https://www.example.com/noticias/2026/robustez")
	lk.Extra = extraJSON(map[string]any{"link": map[string]string{"url": "https://www.example.com/noticias/2026/robustez",
		"title": "Título de prévia de link bem comprido para ver se o cartão quebra a largura do balão",
		"desc":  "Descrição da prévia com várias palavras para ocupar duas linhas e ser cortada com reticências no fim."}})
	lk.Thumb = sceneThumb(400, 400, 31337)
	add(p, model.TypeText, "Link com Extra quebrado: https://exemplo.invalido").Extra = `{"link": "quebrado"}`
	add(p, model.TypeText, "Extra que não é JSON").Extra = `{isso não é json`
	add(p, model.TypeLocation, "").Extra = `{lat: oops`
	lv := add(p, model.TypeLocation, "Estou chegando, me espera na portaria")
	lv.Extra = extraJSON(map[string]any{"lat": -23.55, "lng": -46.63, "name": "", "address": "", "live": true})
	add(p, model.TypePoll, "Enquete com Extra inválido").Extra = "not json"
	add(p, model.TypePoll, "Enquete com opções de tipo errado").Extra = `{"options": 5, "max": "x"}`
	add(p, model.TypePoll, "")
	add(p, model.TypeContact, "").Extra = `[]`
	im := add(p, model.TypeImage, "Miniatura corrompida e arquivo que não existe")
	im.Thumb = []byte("isto não é uma imagem \x00\x01\x02")
	im.MediaPath = missingFile
	bomb := add(p, model.TypeImage, "")
	bomb.Thumb = bombPNG()
	bomb.Width, bomb.Height = 60000, 60000
	add(p, model.TypeImage, "").Width = -5
	lt := add(p, model.TypeSticker, "")
	lt.Extra = `{"animated":true,"lottie":true}`
	an := add(p, model.TypeSticker, "")
	an.Extra = `{"animated":true}`
	an.Thumb = encPNG(stickerImage(96, 4242))
	an.Mime = "image/webp"
	add(p, model.TypeSticker, "").MediaPath = missingFile
	// arquivos animados quebrados (gerados ao "baixar"): ficam parados, sem derrubar nada
	for _, ex := range []string{exCorruptWebP, exHugeWebP, exCorruptLottie} {
		bad := add(p, model.TypeSticker, "")
		bad.Extra, bad.Mime = ex, "image/webp"
	}
	pd := add(p, model.TypeUnsupported, "Aguardando esta mensagem. Isso pode levar algum tempo.")
	pd.Extra = `{"pending":true}`
	vo := add(p, model.TypeUnsupported, "Mensagem de visualização única. Abra no celular.")
	vo.ViewOnce = true
	add(p, model.TypeUnsupported, "")
	vc := add(p, model.TypeVoice, "")
	vc.MediaPath = missingFile
	add(p, model.TypeAudio, "")
	add(p, model.TypeDocument, "").MediaPath = missingFile
	add(p, model.TypeVideo, "").Thumb = []byte{0xff, 0xd8, 0xff}
	q := add(p, model.TypeText, "Respondendo a uma mensagem que não existe mais")
	q.QuotedID, q.QuotedSender, q.QuotedPreview = "ID-QUE-NAO-EXISTE", "", ""
	rx := add(p, model.TypeText, "Reações estranhas")
	rx.Reactions = []model.Reaction{{SenderJID: "", Emoji: ""}, {SenderJID: "123@desconhecido", Emoji: "🤷🏽‍♀️"}}
	add(p, model.TypeSystem, "")
	add(p, model.TypeRevoked, "")
	mt := add(p, model.TypeText, "Menção a @5599999999999 que não é contato e @123")
	mt.Mentions = []string{"5599999999999@s.whatsapp.net", ""}
	add(p, model.MsgType("tipo-desconhecido"), "Tipo que a interface não conhece")
	// recebida com Status 0: nunca deve mostrar relógio
	add(p, model.TypeText, "Última recebida (status zero)")
	return ms
}

var _ = bytes.MinRead
