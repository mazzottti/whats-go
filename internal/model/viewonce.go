package model

import (
	"context"
	"encoding/json"
)

// Mensagens de visualização única (foto, vídeo ou áudio que se vê uma vez). Recebidas, abrem
// uma vez só: ao abrir, o backend marca a mensagem como aberta (campo "vo_opened" em Extra) e
// apaga o que permitiria baixá-la de novo (MediaMeta, MediaPath, Thumb). Com SetViewOnceKeep
// ligada, a interface não marca nada e a mensagem pode ser reaberta neste computador.

const viewOnceOpenedKey = "vo_opened"

// ViewOnceOpener é opcional no Backend (backend.(model.ViewOnceOpener)).
type ViewOnceOpener interface {
	// MarkViewOnceOpened marca como aberta a mensagem de visualização única recebida: grava o
	// estado, esquece MediaMeta, MediaPath e Thumb, avisa o remetente (recibo "played", só com
	// as confirmações de leitura ligadas) e emite EvMessageChanged. O arquivo já baixado fica
	// para quem o está exibindo apagar ao fechar. Mensagem minha, que não é de visualização
	// única ou já aberta: não faz nada.
	MarkViewOnceOpened(ctx context.Context, chatJID, msgID string) error
}

// IsViewOnceMedia diz se é uma foto, vídeo ou áudio de visualização única com conteúdo. A que
// chegou sem conteúdo ("abra no celular") é TypeUnsupported e não conta.
func (m *Message) IsViewOnceMedia() bool {
	return m.ViewOnce && ViewOnceLabel(m.Type) != ""
}

// ViewOnceLabel é o rótulo gravado (em português) da mídia de visualização única do tipo t;
// "" se o tipo não tem visualização única.
func ViewOnceLabel(t MsgType) string {
	switch t {
	case TypeImage:
		return "Foto de visualização única"
	case TypeVideo, TypeGIF:
		return "Vídeo de visualização única"
	case TypeVoice, TypeAudio:
		return "Áudio de visualização única"
	}
	return ""
}

// ViewOnceOpened diz se a mensagem de visualização única já foi aberta: a recebida, por mim
// (neste computador ou no celular); a minha, por quem recebeu.
func (m *Message) ViewOnceOpened() bool {
	if !m.ViewOnce {
		return false
	}
	if m.FromMe {
		return m.Status >= StatusPlayed
	}
	if m.Extra == "" || m.Extra[0] != '{' {
		return false
	}
	var ex map[string]json.RawMessage
	if json.Unmarshal([]byte(m.Extra), &ex) != nil {
		return false
	}
	return string(ex[viewOnceOpenedKey]) == "true"
}

// MarkViewOnceOpened grava em m (não no banco) que a mensagem foi aberta e esquece o que
// permitiria abri-la de novo. Preserva os outros campos de Extra.
func (m *Message) MarkViewOnceOpened() {
	ex := map[string]json.RawMessage{}
	if m.Extra != "" && m.Extra[0] == '{' {
		_ = json.Unmarshal([]byte(m.Extra), &ex)
	}
	if ex == nil {
		ex = map[string]json.RawMessage{}
	}
	ex[viewOnceOpenedKey] = json.RawMessage("true")
	b, _ := json.Marshal(ex)
	m.Extra = string(b)
	m.MediaMeta, m.MediaPath, m.Thumb = nil, "", nil
}
