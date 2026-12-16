package wa

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/model"
)

type histSpec struct {
	convs   int
	msgsPer int
	base    time.Time
	seed    int // separa faixas de números entre históricos diferentes
	full    bool
}

type expChat struct {
	jid      string
	n        int
	unread   int
	pinned   bool
	archived bool
	muted    bool
	names    []string // nomes aceitáveis
	group    bool
}

type histResult struct {
	data  *waHistorySync.HistorySync
	exp   map[string]*expChat
	junk  []string
	nMsgs int
}

func histPN(seed, i int) types.JID {
	return types.NewJID(fmt.Sprintf("55119%02d%06d", seed, i), types.DefaultUserServer)
}
func histLID(seed, i int) types.JID {
	return types.NewJID(fmt.Sprintf("9%02d%012d", seed, i), types.HiddenUserServer)
}
func histGroup(seed, i int) types.JID {
	return types.NewJID(fmt.Sprintf("1203630%02d%09d", seed, i), types.GroupServer)
}

// bigHistory gera um HistorySync sintético determinístico: conversas individuais por número e
// por LID (com pnJID ou com mapeamento), grupos, mensagens de vários tipos, reações, edições,
// enquete com votos, mensagens de sistema e conversas-lixo que não podem aparecer.
func bigHistory(s histSpec) *histResult {
	res := &histResult{exp: map[string]*expChat{}}
	hs := &waHistorySync.HistorySync{SyncType: waHistorySync.HistorySync_INITIAL_BOOTSTRAP.Enum()}
	if s.full {
		hs.SyncType = waHistorySync.HistorySync_FULL.Enum()
	}
	thumb := bytes.Repeat([]byte{0xAB}, 2048)
	for i := 0; i < s.convs; i++ {
		var raw, chat types.JID
		conv := &waHistorySync.Conversation{}
		e := &expChat{}
		kind := i % 10
		switch kind {
		case 7: // conversa por LID com pnJID
			raw, chat = histLID(s.seed, i), histPN(s.seed, i)
			conv.PnJID = proto.String(chat.String())
		case 8: // grupo
			raw = histGroup(s.seed, i)
			chat = raw
			conv.Name = proto.String(fmt.Sprintf("Grupo %d", i))
			e.group = true
			e.names = []string{*conv.Name}
		case 9: // conversa por LID com mapeamento no bloco
			raw, chat = histLID(s.seed, i), histPN(s.seed, i)
			hs.PhoneNumberToLidMappings = append(hs.PhoneNumberToLidMappings, &waHistorySync.PhoneNumberToLIDMapping{
				PnJID: proto.String(chat.String()), LidJID: proto.String(raw.String())})
		default:
			raw, chat = histPN(s.seed, i), histPN(s.seed, i)
		}
		if !e.group {
			push := fmt.Sprintf("Contato %d", i)
			disp := fmt.Sprintf("Exibição %d", i)
			if i%2 == 0 {
				hs.Pushnames = append(hs.Pushnames, &waHistorySync.Pushname{ID: proto.String(chat.String()), Pushname: proto.String(push)})
				e.names = []string{push}
			} else {
				conv.DisplayName = proto.String(disp)
				e.names = []string{disp}
			}
		}
		conv.ID = proto.String(raw.String())
		e.jid = chat.String()
		if i%3 == 0 {
			conv.UnreadCount = proto.Uint32(uint32(i % 5))
			e.unread = i % 5
		}
		if i == 4 {
			conv.MarkedAsUnread = proto.Bool(true)
			conv.UnreadCount = proto.Uint32(0)
			e.unread = -1
		}
		if i < 3 {
			conv.Pinned = proto.Uint32(uint32(1765000000 + i))
			e.pinned = true
		}
		if i%17 == 5 {
			conv.Archived = proto.Bool(true)
			e.archived = true
		}
		if i%11 == 6 {
			conv.MuteEndTime = proto.Uint64(uint64(time.Date(2031, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()))
			e.muted = true
		}
		n := s.msgsPer + (i%7)*s.msgsPer/5
		cbase := s.base.Add(time.Duration(i) * time.Minute)
		other := chat
		if e.group {
			other = histPN(s.seed, 900000+i%40)
		}
		key := func(id string, fromMe bool) *waCommon.MessageKey {
			k := &waCommon.MessageKey{RemoteJID: proto.String(raw.String()), ID: proto.String(id), FromMe: proto.Bool(fromMe)}
			if e.group && !fromMe {
				k.Participant = proto.String(other.String())
			}
			return k
		}
		// o WhatsApp manda da mais nova para a mais antiga
		for j := n - 1; j >= 0; j-- {
			id := fmt.Sprintf("H%d-%d-%d", s.seed, i, j)
			fromMe := j%4 == 0
			web := &waWeb.WebMessageInfo{
				Key:              key(id, fromMe),
				MessageTimestamp: proto.Uint64(uint64(cbase.Add(time.Duration(j/3) * time.Second).Unix())), // 3 por segundo: empates de ts
			}
			if fromMe {
				web.Status = waWeb.WebMessageInfo_READ.Enum()
			}
			switch {
			case j%50 == 1:
				web.Message = &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Mimetype: proto.String("image/jpeg"), Caption: proto.String(fmt.Sprintf("foto %d", j)),
					Width: proto.Uint32(800), Height: proto.Uint32(600), JPEGThumbnail: thumb, MediaKey: bytes.Repeat([]byte{1}, 32), DirectPath: proto.String("/d")}}
			case j%97 == 2 && e.group:
				web.MessageStubType = waWeb.WebMessageInfo_GROUP_PARTICIPANT_ADD.Enum()
				web.MessageStubParameters = []string{histPN(s.seed, 900001).String()}
			case j%61 == 3:
				web.Message = &waE2E.Message{AudioMessage: &waE2E.AudioMessage{PTT: proto.Bool(true), Seconds: proto.Uint32(9), Waveform: bytes.Repeat([]byte{40}, 64)}}
			case j == 5:
				web.Message = &waE2E.Message{PollCreationMessage: &waE2E.PollCreationMessage{Name: proto.String("Q"),
					Options: []*waE2E.PollCreationMessage_Option{{OptionName: proto.String("A")}, {OptionName: proto.String("B")}}}}
				h := sha256Sum("B")
				web.PollUpdates = []*waWeb.PollUpdate{{PollUpdateMessageKey: key("pv", false), Vote: &waE2E.PollVoteMessage{SelectedOptions: [][]byte{h}}}}
			default:
				web.Message = &waE2E.Message{Conversation: proto.String(fmt.Sprintf("mensagem %d da conversa %d com um texto de tamanho médio", j, i))}
			}
			if j%13 == 0 && web.Message != nil {
				web.Reactions = []*waWeb.Reaction{{Key: key("r"+id, !fromMe), Text: proto.String("👍")}}
			}
			conv.Messages = append(conv.Messages, &waHistorySync.HistorySyncMsg{Message: web, MsgOrderID: proto.Uint64(uint64(j))})
		}
		// edição da mensagem 6 (não conta como mensagem)
		conv.Messages = append(conv.Messages, &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{
			Key:              key(fmt.Sprintf("ED%d-%d", s.seed, i), false),
			MessageTimestamp: proto.Uint64(uint64(cbase.Add(time.Hour).Unix())),
			Message: &waE2E.Message{EditedMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
				Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: key(fmt.Sprintf("H%d-%d-6", s.seed, i), false),
				EditedMessage: &waE2E.Message{Conversation: proto.String("editada")}}}}},
		}})
		// mensagem sem conteúdo exibível
		conv.Messages = append(conv.Messages, &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{
			Key:              key(fmt.Sprintf("SK%d-%d", s.seed, i), false),
			MessageTimestamp: proto.Uint64(uint64(cbase.Unix())),
			Message:          &waE2E.Message{SenderKeyDistributionMessage: &waE2E.SenderKeyDistributionMessage{GroupID: proto.String("x")}},
		}})
		e.n = n
		res.nMsgs += n
		hs.Conversations = append(hs.Conversations, conv)
		res.exp[e.jid] = e
	}
	// conversa por LID que é a mesma pessoa de uma conversa por número já presente (mapeamento no bloco)
	if s.convs > 1 {
		dupPN := histPN(s.seed, 1)
		dupLID := histLID(s.seed, 500000)
		hs.PhoneNumberToLidMappings = append(hs.PhoneNumberToLidMappings, &waHistorySync.PhoneNumberToLIDMapping{
			PnJID: proto.String(dupPN.String()), LidJID: proto.String(dupLID.String())})
		c := &waHistorySync.Conversation{ID: proto.String(dupLID.String())}
		for j := 0; j < 5; j++ {
			c.Messages = append(c.Messages, &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{
				Key:              &waCommon.MessageKey{RemoteJID: proto.String(dupLID.String()), ID: proto.String(fmt.Sprintf("DUP%d-%d", s.seed, j))},
				MessageTimestamp: proto.Uint64(uint64(s.base.Add(-time.Hour).Unix() + int64(j))),
				Message:          &waE2E.Message{Conversation: proto.String("pelo LID")},
			}})
		}
		hs.Conversations = append(hs.Conversations, c)
		res.exp[dupPN.String()].n += 5
		res.nMsgs += 5
	}
	// lixo: status, canal, lista de transmissão, conversa vazia, conversa só com mensagem invisível
	junkMsg := func(chat types.JID, id string) *waHistorySync.HistorySyncMsg {
		return &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{
			Key:              &waCommon.MessageKey{RemoteJID: proto.String(chat.String()), ID: proto.String(id), Participant: proto.String(tAna.String())},
			MessageTimestamp: proto.Uint64(uint64(s.base.Unix())),
			Message:          &waE2E.Message{Conversation: proto.String("lixo")},
		}}
	}
	empty := histPN(s.seed, 800000)
	onlyKey := histPN(s.seed, 800001)
	for _, j := range []types.JID{types.StatusBroadcastJID, itNews, itBcast} {
		hs.Conversations = append(hs.Conversations, &waHistorySync.Conversation{ID: proto.String(j.String()),
			Messages: []*waHistorySync.HistorySyncMsg{junkMsg(j, "J"+j.User)}})
		res.junk = append(res.junk, j.String())
	}
	hs.Conversations = append(hs.Conversations, &waHistorySync.Conversation{ID: proto.String(empty.String()), UnreadCount: proto.Uint32(3)})
	hs.Conversations = append(hs.Conversations, &waHistorySync.Conversation{ID: proto.String(onlyKey.String()), Messages: []*waHistorySync.HistorySyncMsg{
		{Message: &waWeb.WebMessageInfo{Key: &waCommon.MessageKey{RemoteJID: proto.String(onlyKey.String()), ID: proto.String("K")},
			MessageTimestamp: proto.Uint64(uint64(s.base.Unix())),
			Message:          &waE2E.Message{SenderKeyDistributionMessage: &waE2E.SenderKeyDistributionMessage{}}}}}})
	res.junk = append(res.junk, empty.String(), onlyKey.String())
	for i := 0; i < s.convs; i++ {
		if i%10 == 7 || i%10 == 9 {
			res.junk = append(res.junk, histLID(s.seed, i).String())
		}
	}
	res.junk = append(res.junk, histLID(s.seed, 500000).String())
	res.data = hs
	return res
}

// check confere o store contra o esperado do histórico.
func (h *histResult) check(t *testing.T, e *itEnv, _ bool) {
	t.Helper()
	all := e.allChats()
	for _, j := range h.junk {
		if _, ok := all[j]; ok {
			t.Errorf("conversa-lixo criada: %s", j)
		}
	}
	bad := 0
	for jid, x := range h.exp {
		ch, ok := all[jid]
		if !ok {
			t.Errorf("faltou a conversa %s", jid)
			continue
		}
		ms := walkBack(t, e.st, jid, 50)
		fw := walkForward(t, e.st, jid, 64)
		if len(ms) != x.n || len(fw) != x.n {
			t.Errorf("%s: %d mensagens (para trás) / %d (para frente), esperado %d", jid, len(ms), len(fw), x.n)
		}
		for k := range ms {
			if k < len(fw) && ms[k].Seq != fw[k].Seq {
				t.Errorf("%s: MessagesBefore e MessagesAfter divergem na posição %d", jid, k)
				break
			}
		}
		checkChatSummary(t, e.st, ch)
		if ch.Unread != x.unread || ch.Pinned != x.pinned || ch.Archived != x.archived || (ch.MutedUntil != 0) != x.muted || ch.IsGroup != x.group {
			t.Errorf("%s: estado %+v, esperado %+v", jid, ch, *x)
		}
		okName := false
		for _, n := range x.names {
			okName = okName || ch.Name == n
		}
		if !okName {
			bad++
			if bad < 5 {
				t.Errorf("%s: nome %q, esperado um de %v", jid, ch.Name, x.names)
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d conversas com nome errado", bad)
	}
}

func sha256Sum(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

// waitNames espera a renomeação assíncrona (refreshAllChatNames) terminar.
func waitNames(e *itEnv, h *histResult) {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		all := e.allChats()
		ok := true
		for jid, x := range h.exp {
			if ch := all[jid]; len(x.names) > 0 && ch.Name != x.names[0] {
				ok = false
				break
			}
		}
		if ok {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func rssKB(field string) int64 {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, field+":") {
			var v int64
			fmt.Sscan(strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(l, field+":"), "kB")), &v)
			return v
		}
	}
	return 0
}

func mb(b uint64) float64 { return float64(b) / (1 << 20) }

func TestITHistoryLarge(t *testing.T) {
	spec := histSpec{convs: 300, msgsPer: 80, base: time.Now().Add(-30 * 24 * time.Hour).Truncate(time.Second), seed: 1}
	if testing.Short() {
		spec.convs, spec.msgsPer = 60, 40
	}
	e := newIT(t)

	// mesmo teto de memória do app (cmd/whats-go/main.go)
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(150 << 20))
	runtime.GC()
	var m0, m1, m2 runtime.MemStats
	runtime.ReadMemStats(&m0)
	h := bigHistory(spec)
	runtime.GC()
	runtime.ReadMemStats(&m1)

	// amostra o heap durante a importação (pico aproximado)
	var peak atomic.Uint64
	stop := make(chan struct{})
	var swg sync.WaitGroup
	swg.Add(1)
	go func() {
		defer swg.Done()
		var ms runtime.MemStats
		tk := time.NewTicker(5 * time.Millisecond)
		defer tk.Stop()
		for {
			runtime.ReadMemStats(&ms)
			if ms.HeapAlloc > peak.Load() {
				peak.Store(ms.HeapAlloc)
			}
			select {
			case <-stop:
				return
			case <-tk.C:
			}
		}
	}()
	e.log.reset()
	start := time.Now()
	e.inject(&events.HistorySync{Data: h.data})
	dur := time.Since(start)
	close(stop)
	swg.Wait()
	waitNames(e, h)
	runtime.GC()
	runtime.ReadMemStats(&m2)

	dbSize := int64(0)
	if st, err := os.Stat(filepath.Join(filepath.Dir(e.cache), "app.db")); err == nil {
		dbSize = st.Size()
	}
	if st, err := os.Stat(filepath.Join(filepath.Dir(e.cache), "app.db-wal")); err == nil {
		dbSize += st.Size()
	}
	t.Logf("HISTÓRICO: %d conversas, %d mensagens importadas em %v (%.0f msg/s)", spec.convs, h.nMsgs, dur.Round(time.Millisecond), float64(h.nMsgs)/dur.Seconds())
	t.Logf("HEAP: entrada (proto do histórico) %.1f MB; pico durante a importação %.1f MB (%.1f MB acima do heap com a entrada); após GC %.1f MB (%.1f MB acima do inicial); alocado no total %.0f MB",
		mb(m1.HeapAlloc-m0.HeapAlloc), mb(peak.Load()), mb(peak.Load())-mb(m1.HeapAlloc), mb(m2.HeapAlloc), mb(m2.HeapAlloc)-mb(m0.HeapAlloc), mb(m2.TotalAlloc-m1.TotalAlloc))
	t.Logf("RSS do processo de teste: atual %d MB, pico %d MB; banco %.1f MB", rssKB("VmRSS")/1024, rssKB("VmHWM")/1024, float64(dbSize)/(1<<20))
	if h.data.Conversations != nil {
		t.Error("as conversas do bloco deveriam ter sido soltas")
	}
	if n := countEv[model.EvMessageNew](e.log, nil); n != 0 {
		t.Errorf("histórico emitiu %d EvMessageNew (deveria só recarregar a lista)", n)
	}
	if countEv[model.EvChatsReset](e.log, nil) == 0 {
		t.Error("EvChatsReset esperado")
	}
	h.check(t, e, true)
	// conteúdo: enquete com voto, edição, reação, sistema
	jg := histGroup(1, 8).String()
	if m, _ := e.st.Message(jg, "H1-8-5"); m == nil || m.Type != model.TypePoll || !strings.Contains(m.Extra, histPN(1, 900008).String()) {
		t.Errorf("enquete do histórico: %+v", m)
	}
	if m, _ := e.st.Message(histPN(1, 0).String(), "H1-0-6"); m == nil || m.Text != "editada" || !m.Edited {
		t.Errorf("edição do histórico: %+v", m)
	}
	if m, _ := e.st.Message(histPN(1, 0).String(), "H1-0-13"); m == nil || len(m.Reactions) != 1 {
		t.Errorf("reação do histórico: %+v", m)
	}
	if m, _ := e.st.Message(histPN(1, 0).String(), "H1-0-4"); m == nil || !m.FromMe || m.Status != model.StatusRead {
		t.Errorf("status de mensagem minha no histórico: %+v", m)
	}
	if m, _ := e.st.Message(jg, "H1-8-1"); m == nil || m.Type != model.TypeImage || m.SenderName == "" || len(m.Thumb) != 2048 {
		t.Errorf("imagem em grupo no histórico: %+v", m)
	}
	// busca (FTS5 se compilado com a tag)
	if res, err := e.st.SearchMessages("conversa 7", "", 5); err != nil || len(res) == 0 {
		t.Errorf("busca após histórico: %v %d", err, len(res))
	}

	// reimportar o mesmo bloco: nada muda, nada duplica
	before := e.allChats()
	e.log.reset()
	start = time.Now()
	e.inject(&events.HistorySync{Data: bigHistory(spec).data})
	t.Logf("REIMPORTAÇÃO idêntica: %v", time.Since(start).Round(time.Millisecond))
	waitNames(e, h)
	after := e.allChats()
	for jid, ch := range before {
		if after[jid] != ch {
			t.Errorf("reimportação mudou %s:\n %+v\n %+v", jid, ch, after[jid])
		}
	}
	h.check(t, e, true)
	if n := countEv[model.EvMessageNew](e.log, nil); n != 0 {
		t.Errorf("reimportação emitiu %d EvMessageNew", n)
	}

	// bloco FULL posterior com estado velho: não pode mexer em não lidas/fixadas das conversas existentes
	old := bigHistory(histSpec{convs: spec.convs, msgsPer: 3, base: spec.base.Add(-90 * 24 * time.Hour), seed: 1, full: true})
	for _, c := range old.data.Conversations {
		c.UnreadCount = proto.Uint32(77)
		c.Pinned = proto.Uint32(0)
		for _, m := range c.Messages { // ids novos (mensagens mais antigas)
			m.Message.Key.ID = proto.String("OLD" + m.Message.Key.GetID())
		}
	}
	e.inject(&events.HistorySync{Data: old.data})
	waitNames(e, h)
	for jid, x := range h.exp {
		ch := e.allChats()[jid]
		if ch.Unread != x.unread || ch.Pinned != x.pinned {
			t.Errorf("%s: bloco FULL alterou estado: %+v", jid, ch)
			break
		}
		if ch.LastTS != before[jid].LastTS || ch.LastPreview != before[jid].LastPreview {
			t.Errorf("%s: mensagens mais antigas mudaram a prévia", jid)
			break
		}
	}
	// mensagem ao vivo depois do histórico soma às não lidas do histórico
	j := histPN(1, 3)
	e.inject(live(j, j, "LIVE-AFTER", time.Now(), txt("nova")))
	if ch := e.chat(j); ch.Unread != h.exp[j.String()].unread+1 || ch.LastPreview != "nova" {
		t.Errorf("ao vivo após histórico: %+v", ch)
	}
}

// TestITHistoryPushNamesAndLID: bloco PUSH_NAME separado (como o WhatsApp manda) renomeia conversas.
func TestITHistoryPushNamesAndLID(t *testing.T) {
	e := newIT(t)
	h := bigHistory(histSpec{convs: 12, msgsPer: 5, base: time.Now().Add(-time.Hour), seed: 3})
	h.data.Pushnames = nil
	e.inject(&events.HistorySync{Data: h.data})
	pn := &waHistorySync.HistorySync{SyncType: waHistorySync.HistorySync_PUSH_NAME.Enum()}
	for i := 0; i < 12; i++ {
		if i%10 == 8 {
			continue
		}
		pn.Pushnames = append(pn.Pushnames, &waHistorySync.Pushname{ID: proto.String(histPN(3, i).String()), Pushname: proto.String(fmt.Sprintf("PN %d", i))})
	}
	pn.Pushnames = append(pn.Pushnames, &waHistorySync.Pushname{ID: proto.String(histPN(3, 99).String()), Pushname: proto.String("-")})
	e.inject(&events.HistorySync{Data: pn})
	for k := range h.exp {
		h.exp[k].names = nil
	}
	for i := 0; i < 12; i++ {
		if i%10 != 8 {
			h.exp[histPN(3, i).String()].names = []string{fmt.Sprintf("PN %d", i)}
		}
	}
	waitNames(e, h)
	for i := 0; i < 12; i++ {
		if i%10 == 8 {
			continue
		}
		if ch := e.chat(histPN(3, i)); ch == nil || ch.Name != fmt.Sprintf("PN %d", i) {
			t.Errorf("conversa %d: %+v", i, ch)
		}
	}
	if len(e.allChats()) != 12 {
		t.Errorf("conversas: %d", len(e.allChats()))
	}
}
