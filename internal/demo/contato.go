package demo

import (
	"strings"
	"time"

	"whats-go/internal/model"
)

// Simulações da nota do contato vinda do celular e de chamadas recebidas (autoteste).

// SimulateCall simula uma chamada recebida ao vivo de chat. Com model.SetRejectCalls ligado e
// chamada individual, ela é recusada (conta em Calls("rejectcall")) e vira "Chamada …
// recusada"; senão, "Chamada … perdida". Devolve o ID do aviso.
func (b *Backend) SimulateCall(chat string, video bool) string {
	id := "call-" + b.newID()
	kind := "voz"
	if video {
		kind = "vídeo"
	}
	text := "Chamada de " + kind + " perdida"
	if v, _ := b.st.Setting(model.SetRejectCalls); v == "1" && !strings.HasSuffix(chat, "@g.us") {
		_ = b.check("rejectcall")
		text = model.RejectedCallText(video)
	}
	m := &model.Message{ChatJID: chat, ID: id, SenderJID: chat, SenderName: b.DisplayName(chat),
		TS: time.Now().Unix(), Type: model.TypeSystem, Text: text}
	if ins, err := b.st.PutMessage(m, true, true); err != nil || !ins {
		return ""
	}
	b.emit(model.EvMessageNew{ChatJID: chat, ID: id})
	b.emit(model.EvChat{JID: chat})
	return id
}

// SimulatePhoneNote simula uma nota recebida do celular (mark identifica a versão).
func (b *Backend) SimulatePhoneNote(chat, text string, mark int64) {
	if ch, _ := b.st.PutRemoteContactNote(chat, text, text == "", time.Now().Unix(), mark); ch {
		b.emit(model.EvContactNote{ChatJID: chat})
	}
}
