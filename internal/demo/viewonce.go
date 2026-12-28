package demo

import (
	"context"
	"errors"

	"whats-go/internal/model"
)

var errViewOnceOpened = errors.New("esta mensagem de visualização única já foi aberta")

// MarkViewOnceOpened implementa model.ViewOnceOpener como o backend real, sem o recibo.
func (b *Backend) MarkViewOnceOpened(ctx context.Context, chatJID, msgID string) error {
	err := b.enter("viewonce") // conta as chamadas (autoteste)
	defer b.leave("viewonce")
	if err != nil {
		return err
	}
	m, err := b.st.Message(chatJID, msgID)
	if err != nil || m == nil || m.FromMe || !m.ViewOnce || m.ViewOnceOpened() {
		return err
	}
	m.MarkViewOnceOpened()
	if err := b.st.UpdateMessage(m); err != nil {
		return err
	}
	b.emit(model.EvMessageChanged{ChatJID: chatJID, ID: msgID})
	return nil
}

// viewOnceChat acrescenta à conversa (de uma pessoa) mensagens de visualização única: foto e
// vídeo recebidos ainda fechados, uma foto já aberta, um áudio, e duas minhas (uma aberta por
// quem recebeu). A foto recebida vem com miniatura, como dados antigos: ela não deve aparecer.
func (s *seeder) viewOnceChat(jid string, from *person, after int64) []*model.Message {
	at := func(min int) int64 { return after + int64(min)*60 }
	vo := func(m *model.Message) *model.Message { m.ViewOnce = true; return m }
	opened := vo(s.msg(jid, from, at(1), model.TypeText, ""))
	s.image(opened, 1080, 1350)
	opened.MarkViewOnceOpened()
	mine := vo(s.msg(jid, nil, at(2), model.TypeText, ""))
	s.image(mine, 1280, 960)
	mine.Thumb, mine.Status = nil, model.StatusDelivered
	seen := vo(s.msg(jid, nil, at(3), model.TypeVideo, ""))
	seen.Mime, seen.Duration, seen.Status = "video/mp4", 8, model.StatusPlayed
	aud := vo(s.msg(jid, from, at(4), model.TypeText, ""))
	s.voice(aud, 6)
	again := vo(s.msg(jid, from, at(5), model.TypeText, ""))
	s.image(again, 960, 1280)
	again.Thumb = nil
	vid := vo(s.msg(jid, from, at(6), model.TypeVideo, "legenda que só aparece ao abrir"))
	vid.Width, vid.Height, vid.Duration, vid.Mime, vid.FileSize = 1280, 720, 9, "video/mp4", 900_000
	img := vo(s.msg(jid, from, at(7), model.TypeText, "olha isso"))
	s.image(img, 1280, 960)
	return []*model.Message{opened, mine, seen, aud, again, vid, img}
}
