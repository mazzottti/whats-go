package ui

import (
	"strings"

	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// notify mostra uma notificação nativa para uma mensagem recebida, a menos que a
// janela esteja em foco com essa conversa aberta, a conversa esteja silenciada ou a
// mensagem seja minha. Respeita as configurações (ativar, prévia do texto e som).
// Clicar abre a conversa (ação app.open-chat).
func (a *App) notify(chatJID, id string) {
	if !a.settingOn(model.SetNotify, true) {
		return
	}
	if a.isActive() && a.chat.jid == chatJID {
		return
	}
	m, err := a.st.Message(chatJID, id)
	if err != nil || m == nil || m.FromMe || m.Type == model.TypeSystem {
		return
	}
	if c, _ := a.st.Chat(chatJID); c != nil && isMuted(c) {
		return
	}
	title := plainStyles(a.chatName(chatJID))
	// uma linha curta e sem marcadores: o sistema não interpreta a formatação do WhatsApp,
	// e texto longo ou com quebras de linha estica o aviso
	body := plainStyles(oneLine(previewText(m)))
	if r := []rune(body); len(r) > notifyMaxRunes {
		body = strings.TrimSpace(string(r[:notifyMaxRunes])) + "…"
	}
	if isGroupJID(chatJID) {
		body = firstName(plainStyles(a.senderName(m.SenderJID, m.SenderName))) + ": " + body
	}
	if !a.settingOn(model.SetNotifyPreview, true) {
		body = i18n.T("Nova mensagem")
	}
	a.notifier("chat-"+chatJID, title, body, chatJID)
	if a.settingOn(model.SetNotifySound, false) {
		a.beep()
	}
}

// notifyMaxRunes limita o texto da mensagem no aviso do sistema.
const notifyMaxRunes = 120

// sendNotification é o notificador real (GNotification).
func (a *App) sendNotification(id, title, body, chatJID string) {
	n := gio.NewNotification(title)
	n.SetBody(body)
	n.SetCategory("im.received")
	n.SetDefaultActionAndTarget("app.open-chat", glib.NewVariantString(chatJID))
	a.app.SendNotification(id, n)
}
