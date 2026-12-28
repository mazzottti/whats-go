package store

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"whats-go/internal/model"
)

// normalize deixa minúsculo e sem acentos, para busca de conversas por nome.
func normalize(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range norm.NFD.String(s) {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

const previewMax = 120 // runas

// Preview gera o texto curto mostrado na lista de conversas.
func Preview(m *model.Message) string {
	if m.IsViewOnceMedia() {
		return model.ViewOnceLabel(m.Type) // sem a legenda: ela só aparece ao abrir
	}
	t := strings.Join(strings.Fields(m.Text), " ")
	label := ""
	switch m.Type {
	case model.TypeImage:
		label = "Foto"
	case model.TypeVideo:
		label = "Vídeo"
	case model.TypeGIF:
		label = "GIF"
	case model.TypeAudio:
		label = "Áudio"
	case model.TypeVoice:
		label = "Mensagem de voz"
	case model.TypeDocument:
		label = "Documento"
		if m.FileName != "" {
			label = m.FileName
		}
	case model.TypeSticker:
		label = "Figurinha"
	case model.TypeLocation:
		label = "Localização"
	case model.TypeContact:
		label = "Contato"
	case model.TypePoll:
		label = "Enquete"
	case model.TypeEvent:
		label = "Evento"
	case model.TypeRevoked:
		return "Mensagem apagada"
	case model.TypeUnsupported:
		if t == "" {
			return "Mensagem não suportada"
		}
	}
	switch {
	case label == "":
	case t == "":
		t = label
	default:
		t = label + ": " + t
	}
	if r := []rune(t); len(r) > previewMax {
		t = string(r[:previewMax]) + "…"
	}
	return t
}

// escapeLike escapa curingas do LIKE (usar com ESCAPE '\').
func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}
