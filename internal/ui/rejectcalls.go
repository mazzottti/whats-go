package ui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// Recusar chamadas automaticamente (Configurações › Conversas). Quem recusa é o backend
// (internal/wa/contato.go), lendo model.SetRejectCalls a cada chamada recebida.

const (
	rejectCallsTitle = "Recusar chamadas automaticamente"
	// SUPOSIÇÃO: a recusa enviada por um aparelho vinculado encerra o toque nos outros
	// aparelhos (como recusar no próprio celular); só a conta real confirma.
	rejectCallsSub = "Com o app aberto, chamadas de voz e vídeo de uma pessoa são recusadas assim que chegam, e quem ligou vê a chamada recusada. Chamadas de grupo não são recusadas."
)

func (s *settingsUI) buildCalls(a *App, box *gtk.Box) {
	box.Append(label(i18n.T("Chamadas"), "set-group"))
	s.rejectCalls = newSwitch(a.settingOn(model.SetRejectCalls, false))
	box.Append(settingRow(i18n.T(rejectCallsTitle), i18n.T(rejectCallsSub), s.rejectCalls))
	s.bindSwitch(a, s.rejectCalls, model.SetRejectCalls, nil)
}
