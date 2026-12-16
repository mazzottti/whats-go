package demo

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"whats-go/internal/model"
)

const setDemoTasks = "demo_tasks_seeded"

// seedTasks cria tarefas de demonstração uma vez por banco: texto com comentário, prazo
// vencido e anotações, foto sem comentário, mensagem de voz com prazo futuro e uma avulsa concluída.
func (b *Backend) seedTasks() {
	if v, _ := b.st.Setting(setDemoTasks); v != "" {
		return
	}
	now := time.Now()
	day := func(n int) int64 {
		y, m, d := now.AddDate(0, 0, n).Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.Local).Unix()
	}
	type want struct {
		typ          model.MsgType
		comment      string
		due, created int64
	}
	wants := []want{
		{model.TypeText, "Responder sobre o orçamento", day(-2), now.Add(-72 * time.Hour).Unix()},
		{model.TypeImage, "", 0, now.Add(-3 * time.Hour).Unix()},
		{model.TypeVoice, "Ouvir com calma e retornar", day(3), now.Add(-26 * time.Hour).Unix()},
	}
	cs, _ := b.st.Chats(false)
	used := map[string]bool{} // uma conversa por tarefa, para variar a origem
	for _, w := range wants {
	search:
		for _, c := range cs {
			if used[c.JID] {
				continue
			}
			ms, _ := b.st.MessagesBefore(c.JID, nil, 200)
			for i := len(ms) - 1; i >= 0; i-- {
				m := &ms[i]
				if m.Type != w.typ || m.FromMe || (w.typ == model.TypeText && len(m.Text) < 25) || (w.typ == model.TypeImage && len(m.Thumb) == 0) {
					continue
				}
				t := model.Task{ChatJID: m.ChatJID, MsgID: m.ID, MsgType: m.Type, Preview: demoPreview(m),
					Sender: b.DisplayName(m.SenderJID), ChatName: c.Name, MsgTS: m.TS, Thumb: m.Thumb,
					Comment: w.comment, Created: w.created, Due: w.due}
				_ = b.st.PutTask(&t)
				if w.typ == model.TypeText && t.ID != 0 {
					b.seedTaskNotes(t.ID, now)
				}
				used[c.JID] = true
				break search
			}
		}
	}
	_ = b.st.PutTask(&model.Task{Comment: "Renovar o seguro do carro", Created: now.Add(-96 * time.Hour).Unix(),
		Done: now.Add(-20 * time.Hour).Unix()})
	_ = b.st.SetSetting(setDemoTasks, "1")
}

// seedTaskNotes escreve as anotações da tarefa de texto, em dias diferentes: só texto, com
// foto (gerada aqui; o store guarda a cópia dele) e com um bloco de código.
func (b *Backend) seedTaskNotes(id int64, now time.Time) {
	photo := filepath.Join(b.mediaDir, "anotacao-demo.jpg")
	if os.WriteFile(photo, encJPEG(scene(640, 480, 7, 0.3), 85), 0o600) != nil {
		photo = ""
	}
	defer os.Remove(photo)
	notes := []struct {
		text, image string
		ago         time.Duration
	}{
		{"Pedi o orçamento atualizado para o fornecedor.", "", 50 * time.Hour},
		{"Chegou: R$ 4.200, com entrega em 10 dias.\nFalta confirmar a forma de pagamento.", "", 26 * time.Hour},
		{"Foto da proposta impressa.", photo, 20 * time.Hour},
		{"Conta das parcelas para levar na ligação:\n```python\ntotal = 4200\nparcelas = 3\nprint(f\"{parcelas}x de R$ {total / parcelas:.2f}\")  # 3x de R$ 1400.00\n```", "", 5 * time.Hour},
		{"Antes de fechar:\n* [x] Conferir o orçamento\n* Confirmar o prazo de entrega\n* Combinar a forma de pagamento", "", 2 * time.Hour},
	}
	for _, n := range notes {
		_ = b.st.AddTaskNote(&model.TaskNote{TaskID: id, Text: n.text, Image: n.image, TS: now.Add(-n.ago).Unix()})
	}
}

// demoPreview imita a prévia que a interface grava (só os tipos semeados).
func demoPreview(m *model.Message) string {
	switch m.Type {
	case model.TypeImage:
		if m.Text != "" {
			return "📷 " + m.Text
		}
		return "📷 Foto"
	case model.TypeVoice:
		return fmt.Sprintf("🎤 Mensagem de voz (%d:%02d)", m.Duration/60, m.Duration%60)
	}
	return m.Text
}
