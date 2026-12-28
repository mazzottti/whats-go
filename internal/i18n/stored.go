package i18n

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// Textos que o app grava no banco: mensagens de sistema, avisos e rótulos de prévia. São
// gravados sempre em português e traduzidos só na exibição, por Stored e StoredLabel; assim a
// troca de idioma vale também para o que já está gravado.

// storedExact: frases gravadas inteiras.
func storedExact() map[string]string {
	return map[string]string{
		"Foto":                   "Photo",
		"Vídeo":                  "Video",
		"Áudio":                  "Audio",
		"Mensagem de voz":        "Voice message",
		"Documento":              "Document",
		"Figurinha":              "Sticker",
		"Localização":            "Location",
		"Contato":                "Contact",
		"Enquete":                "Poll",
		"Evento":                 "Event",
		"Mensagem apagada":       "Deleted message",
		"Mensagem não suportada": "Unsupported message",
		"Mensagem não suportada neste aplicativo. Veja no celular.": "Message not supported in this app. Check your phone.",
		"Aguardando esta mensagem. Isso pode levar algum tempo.":    "Waiting for this message. This may take a while.",
		"Mensagem de visualização única. Abra no celular.":          "View once message. Open it on your phone.",
		"Foto de visualização única":                                "View once photo",
		"Vídeo de visualização única":                               "View once video",
		"Áudio de visualização única":                               "View once audio",
		"Chamada de voz":                                            "Voice call",
		"Chamada de vídeo":                                          "Video call",
		"Chamada de voz perdida":                                    "Missed voice call",
		"Chamada de vídeo perdida":                                  "Missed video call",
		"Chamada de voz recusada":                                   "Declined voice call",
		"Chamada de vídeo recusada":                                 "Declined video call",
		"Você entrou usando o link de convite":                      "You joined using the invite link",
		"Você foi adicionado ao grupo":                              "You were added to the group",
		"O grupo foi desativado":                                    "The group was deactivated",
		"Você":                                                      "You",
		"você":                                                      "you",
		"Alguém":                                                    "Someone",
		"alguém":                                                    "someone",
		"Grupo":                                                     "Group",
		// prévias com ícone (lista de tarefas)
		"📷 Foto":                      "📷 Photo",
		"🎥 Vídeo":                     "🎥 Video",
		"🎵 Áudio":                     "🎵 Audio",
		"📄 Documento":                 "📄 Document",
		"📍 Localização":               "📍 Location",
		"👤 Contato":                   "👤 Contact",
		"🚫 Esta mensagem foi apagada": "🚫 This message was deleted",
	}
}

// storedFmt é um modelo com partes variáveis. args tem uma letra por verbo de formato, que diz
// o que fazer com a parte capturada: n = quem (Você, Alguém ou um nome), l = lista de nomes
// ("Ana, Beto e você"), d = duração ("7 dias"), - = mantém. Um r a mais no fim aceita qualquer
// texto depois do modelo, mantido como está (legenda, nome de arquivo). label marca os rótulos
// de prévia, que StoredLabel também traduz.
type storedFmt struct {
	pt, en, args string
	label        bool
}

func storedFmts() []storedFmt {
	return []storedFmt{
		{"%s ativou as mensagens temporárias (%s)", "%s turned on disappearing messages (%s)", "nd", false},
		{"%s desativou as mensagens temporárias", "%s turned off disappearing messages", "n", false},
		{"%s enviou o histórico de mensagens para %s. Veja essas mensagens no celular.", "%s sent the message history to %s. See these messages on your phone.", "nl", false},
		{"%s enviou o histórico de mensagens para %s", "%s sent the message history to %s", "nl", false},
		{"%s enviou o histórico de mensagens", "%s sent the message history", "n", false},
		{"%s criou o grupo “%s”", "%s created the group “%s”", "n-", false},
		{"%s mudou o nome do grupo para “%s”", "%s changed the group name to “%s”", "n-", false},
		{"%s mudou a descrição do grupo", "%s changed the group description", "n", false},
		{"%s apagou a descrição do grupo", "%s deleted the group description", "n", false},
		{"%s mudou a imagem do grupo", "%s changed the group photo", "n", false},
		{"%s adicionou %s", "%s added %s", "nl", false},
		{"%s removeu %s como admin", "%s removed %s as admin", "nl", false},
		{"%s removeu %s", "%s removed %s", "nl", false},
		{"%s tornou %s admin", "%s made %s admin", "nl", false},
		{"%s entrou usando o link de convite", "%s joined using the invite link", "l", false},
		{"%s entrou", "%s joined", "l", false},
		{"%s saiu", "%s left", "l", false},
		{"%s mudou de número", "%s changed their phone number", "n", false},
		{"%s fixou uma mensagem", "%s pinned a message", "n", false},
		{"Chamada de voz (%d:%02d)", "Voice call (%d:%02d)", "--", false},
		{"Chamada de vídeo (%d:%02d)", "Video call (%d:%02d)", "--", false},
		{"Convite para o grupo “%s”", "Invitation to join the group “%s”", "-r", true},
		{"%d contatos", "%d contacts", "-", true},
		{"Contato: %d contatos", "Contact: %d contacts", "-", true},
		{"Mensagem de voz (%d:%02d)", "Voice message (%d:%02d)", "--", true},
		{"🎤 Mensagem de voz (%s)", "🎤 Voice message (%s)", "-", true},
		{"Foto: %s", "Photo: %s", "-", true},
		{"Vídeo: %s", "Video: %s", "-", true},
		{"Áudio: %s", "Audio: %s", "-", true},
		{"Mensagem de voz: %s", "Voice message: %s", "-", true},
		{"Documento: %s", "Document: %s", "-", true},
		{"Figurinha: %s", "Sticker: %s", "-", true},
		{"Localização: %s", "Location: %s", "-", true},
		{"Contato: %s", "Contact: %s", "-", true},
		{"Enquete: %s", "Poll: %s", "-", true},
		{"Evento: %s", "Event: %s", "-", true},
	}
}

func init() {
	// registra tudo em T: o TestTables confere os verbos e aceita os textos como traduzidos
	register(func() map[string]string {
		m := storedExact()
		for _, f := range storedFmts() {
			m[f.pt] = f.en
		}
		return m
	})
}

type storedModel struct {
	re    *regexp.Regexp
	en    string // com %s no lugar de cada verbo
	args  string
	label bool
}

var (
	storedOnce   sync.Once
	storedTable  map[string]string
	storedModels []storedModel
	durationRe   *regexp.Regexp
)

// loadStored monta as tabelas na primeira tradução em inglês: em português nada é compilado.
func loadStored() {
	storedTable = storedExact()
	fmts := storedFmts()
	// o mais longo primeiro: "%s removeu %s como admin" antes de "%s removeu %s"
	slices.SortStableFunc(fmts, func(a, b storedFmt) int { return len(b.pt) - len(a.pt) })
	verbRe := regexp.MustCompile(`%[-+# 0-9.]*[a-zA-Z%]`)
	for _, f := range fmts {
		var b strings.Builder
		b.WriteString(`(?s)^`)
		pt, last := f.pt, 0
		for _, loc := range verbRe.FindAllStringIndex(pt, -1) {
			b.WriteString(regexp.QuoteMeta(pt[last:loc[0]]))
			switch pt[loc[0]:loc[1]] {
			case "%d":
				b.WriteString(`(\d+)`)
			case "%02d":
				b.WriteString(`(\d{2,})`)
			default:
				b.WriteString(`(.+?)`)
			}
			last = loc[1]
		}
		b.WriteString(regexp.QuoteMeta(pt[last:]))
		en := verbRe.ReplaceAllString(f.en, "%s")
		if strings.HasSuffix(f.args, "r") {
			b.WriteString(`(.*)`)
			en += "%s"
		}
		b.WriteString(`$`)
		storedModels = append(storedModels, storedModel{regexp.MustCompile(b.String()), en, f.args, f.label})
	}
	durationRe = regexp.MustCompile(`^(\d+) (horas|dias|segundos)$`)
}

// Stored traduz um texto gravado pelo app (mensagem de sistema, aviso, prévia). Em português,
// ou sem tradução conhecida, devolve s. Use só em texto gerado pelo app: os modelos com nomes
// ("Ana saiu") também casariam com uma mensagem escrita por alguém; para prévias que podem ser
// texto da pessoa, use StoredLabel.
func Stored(s string) string { return stored(s, false) }

// StoredLabel traduz só frases inteiras e rótulos de prévia ("Foto: legenda", "Mensagem de voz
// (0:12)"), seguro para prévias que podem ser texto escrito por alguém (citação, última
// mensagem da conversa).
func StoredLabel(s string) string { return stored(s, true) }

func stored(s string, labelOnly bool) string {
	if lang != EN || s == "" {
		return s
	}
	storedOnce.Do(loadStored)
	if t, ok := storedTable[s]; ok {
		return t
	}
	for _, m := range storedModels {
		if labelOnly && !m.label {
			continue
		}
		sub := m.re.FindStringSubmatch(s)
		if sub == nil {
			continue
		}
		args := make([]any, len(sub)-1)
		for i, a := range sub[1:] {
			kind := byte('-')
			if i < len(m.args) {
				kind = m.args[i]
			}
			args[i] = storedArg(a, kind)
		}
		return fmt.Sprintf(m.en, args...)
	}
	return s
}

var storedWho = map[string]string{"Você": "You", "você": "you", "Alguém": "Someone", "alguém": "someone"}

func storedArg(a string, kind byte) string {
	switch kind {
	case 'n':
		if t, ok := storedWho[a]; ok {
			return t
		}
	case 'l':
		return storedList(a)
	case 'd':
		if m := durationRe.FindStringSubmatch(a); m != nil {
			unit := map[string]string{"horas": "hour", "dias": "day", "segundos": "second"}[m[2]]
			if m[1] != "1" {
				unit += "s"
			}
			return m[1] + " " + unit
		}
	}
	return a
}

// storedList traduz "Ana, Beto e você" para "Ana, Beto and you".
func storedList(a string) string {
	i := strings.LastIndex(a, " e ")
	if i < 0 {
		if t, ok := storedWho[a]; ok {
			return t
		}
		return a
	}
	names := append(strings.Split(a[:i], ", "), a[i+3:])
	for k, n := range names {
		if t, ok := storedWho[n]; ok {
			names[k] = t
		}
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}
