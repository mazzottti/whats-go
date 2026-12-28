package ui

import (
	"fmt"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
	"whats-go/internal/spell"
)

// Seção Idioma das configurações: aplicativo, transcrição de áudios e corretor.

// cada idioma aparece no próprio idioma, para quem não lê o atual achar o seu
var appLangs = []choice{{"", ""}, {i18n.PT, "Português (Brasil)"}, {i18n.EN, "English"}} // i18n: não traduz

func (s *settingsUI) buildLanguage(a *App) gtk.Widgetter {
	sc, box := sectionPage("")
	box.Append(label(i18n.T("Idioma do aplicativo"), "set-group"))
	cur := a.setting(model.SetAppLang, "")
	s.appLang = map[string]*gtk.CheckButton{}
	for _, c := range appLangs {
		name := c.label
		if c.value == "" {
			sys := "Português"
			if i18n.SystemLang() == i18n.EN {
				sys = "English" // i18n: não traduz
			}
			name = fmt.Sprintf(i18n.T("Automático (sistema: %s)"), sys)
		}
		cb := gtk.NewCheckButtonWithLabel(name)
		cb.AddCSSClass("set-radio")
		if c.value != "" {
			cb.SetGroup(s.appLang[""])
		}
		cb.SetActive(c.value == cur)
		cb.ConnectToggled(func() {
			if cb.Active() && !s.loading {
				a.setSetting(model.SetAppLang, c.value)
				s.askRestart(c.value)
			}
		})
		s.appLang[c.value] = cb
		box.Append(cb)
	}
	s.langNote = wrapped(i18n.T("Muda menus, botões, avisos e datas. Suas mensagens não são traduzidas."), "set-sub", "set-note")
	box.Append(s.langNote)
	s.langBox = vbox(0)
	box.Append(s.langBox)
	s.askRestart(cur)

	box.Append(label(i18n.T("Transcrição de áudios"), "set-group"))
	s.buildModel(a, box)
	s.lang = dropDown(langChoices, a.setting(model.SetWhisperLang, "auto"))
	box.Append(settingRow(i18n.T("Idioma falado"), i18n.T("Automático descobre o idioma de cada áudio."), s.lang))
	s.bindDrop(a, s.lang, langChoices, model.SetWhisperLang, nil)

	box.Append(label(i18n.T("Corretor ortográfico"), "set-group"))
	s.spell = dropDown(spellChoices, a.setting(model.SetSpellLang, "auto"))
	note := i18n.T("Sublinha as palavras erradas. Clique com o botão direito numa palavra sublinhada para ver sugestões.")
	if why := spell.Unavailable(a.o.SpellDirs); why != "" {
		s.spell.SetSensitive(false)
		note = i18n.T(why)
	}
	box.Append(settingRow(i18n.T("Idioma da escrita"), i18n.T("Automático usa o idioma do sistema."), s.spell))
	box.Append(wrapped(note, "set-sub", "set-note"))
	s.bindDrop(a, s.spell, spellChoices, model.SetSpellLang, a.chat.composer.spell.apply)
	return sc
}

// askRestart oferece o reinício se lang ("" = o do sistema) não é o idioma em uso. A linha
// aparece no idioma escolhido, que é o de quem vai usá-lo.
func (s *settingsUI) askRestart(lang string) {
	removeAll(s.langBox)
	if lang == "" {
		lang = i18n.SystemLang()
	}
	change := lang != i18n.Lang()
	s.langNote.SetVisible(!change)
	if !change {
		return
	}
	title, sub, act := "Reinicie para usar em português", "O Whats-Go fecha e abre de novo. Você continua conectado.", "Reiniciar agora" // i18n: não traduz
	if lang == i18n.EN {
		title, sub, act = "Restart to use in English", "Whats-Go closes and opens again. You stay connected.", "Restart now" // i18n: não traduz
	}
	b := gtk.NewButtonWithLabel(act)
	b.AddCSSClass("primary")
	b.SetVAlign(gtk.AlignCenter)
	b.ConnectClicked(func() { s.panel.a.restart() })
	s.langBox.Append(settingRow(title, sub, b))
}
