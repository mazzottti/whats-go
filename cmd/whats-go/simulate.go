package main

// Modo de simulação (flag oculta --simulate): monta o conjunto REAL — store SQLite, media.Tools e
// wa.Client — em diretório temporário, sem conectar à rede, e injeta um roteiro de eventos
// sintéticos da whatsmeow (pareamento → histórico → mensagens ao vivo → recibos → digitando)
// pelo mesmo handler que recebe os eventos da rede. Serve para ver a interface sobre o caminho
// de código real sem conta. Nada é gravado fora do diretório temporário.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/media"
	"whats-go/internal/model"
	"whats-go/internal/store"
	"whats-go/internal/ui"
	"whats-go/internal/wa"
)

// takeFlag remove a flag booleana oculta name (ex.: "simulate") de os.Args e diz se estava lá.
func takeFlag(name string) bool {
	found := false
	out := os.Args[:1]
	for _, a := range os.Args[1:] {
		if a == "-"+name || a == "--"+name {
			found = true
			continue
		}
		out = append(out, a)
	}
	os.Args = out
	return found
}

// takeDuration remove a flag oculta --name=DURAÇÃO (ex.: --stress=5m) de os.Args; 0 se ausente.
func takeDuration(name string) time.Duration {
	var d time.Duration
	out := os.Args[:1]
	for _, a := range os.Args[1:] {
		for _, p := range []string{"-" + name + "=", "--" + name + "="} {
			if v, ok := strings.CutPrefix(a, p); ok {
				d, _ = time.ParseDuration(v)
				a = ""
			}
		}
		if a != "" {
			out = append(out, a)
		}
	}
	os.Args = out
	return d
}

// simBackend é o wa.Client real; só Start/Stop/Logout trocam a rede pelo roteiro.
type simBackend struct {
	*wa.Client
	stress func(ctx context.Context) // carga do teste de memória (nil fora dele)
	once   sync.Once
	cancel context.CancelFunc
	done   chan struct{}
}

func (s *simBackend) Start(ctx context.Context) error {
	s.once.Do(func() {
		ctx, s.cancel = context.WithCancel(ctx)
		s.done = make(chan struct{})
		go func() {
			defer close(s.done)
			runScript(ctx, s.Client, s.stress)
		}()
	})
	return nil
}

func (s *simBackend) Stop() {
	if s.cancel != nil {
		s.cancel()
		<-s.done
	}
}

func (s *simBackend) Logout() error { return fmt.Errorf("simulação: logout indisponível") }

// runSimulate monta o conjunto real em diretório temporário e abre a interface.
func runSimulate(o ui.Options) int {
	tmp, err := os.MkdirTemp("", "whatsmazz-sim-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		return 1
	}
	defer os.RemoveAll(tmp)
	dataDir, cacheDir := filepath.Join(tmp, "data"), filepath.Join(tmp, "cache")
	st, err := store.Open(filepath.Join(tmp, "app.db"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "erro ao abrir o store:", err)
		return 1
	}
	tools, err := media.New(media.Config{CacheDir: cacheDir, DataDir: dataDir})
	if err != nil {
		st.Close()
		fmt.Fprintln(os.Stderr, "erro:", err)
		return 1
	}
	cli, err := wa.New(wa.Config{DataDir: dataDir, Store: st, Media: tools})
	if err != nil {
		st.Close()
		fmt.Fprintln(os.Stderr, "erro:", err)
		return 1
	}
	rb := &realBackend{st: st, tools: tools, wa: cli, cancel: func() {}, player: media.NewPlayer()}
	defer rb.close()
	// sessão "pareada" e agenda de contatos (o que a whatsmeow teria no session.db)
	for _, err := range []error{
		cli.PairForTest(simMe.String(), simMeLID.String(), "Felipe"),
		cli.PutContactForTest(simAna.String(), "Ana Souza", "Aninha"),
		cli.PutContactForTest(simMae.String(), "Mãe", "Rosa"),
		cli.PutContactForTest(simBeto.String(), "", "Beto"),
		cli.PutContactForTest(simCarlaL.String(), "", "Carla"),
	} {
		if err != nil {
			fmt.Fprintln(os.Stderr, "simulação:", err)
			return 1
		}
	}
	sim := &simBackend{Client: cli}
	if o.Stress > 0 {
		sim.stress = func(ctx context.Context) {
			stressSetup(cli, st, tools)
			stressEvents(ctx, cli, o.Stress)
		}
	}
	defer sim.Stop()
	o.Store, o.Backend, o.Media, o.Tools, o.OnActive = st, sim, rb, tools, cli.SetActive
	return ui.Run(o)
}

// --- roteiro ---

var (
	simMe      = types.NewJID("5511912345678", types.DefaultUserServer)
	simMeLID   = types.NewJID("100000000000001", types.HiddenUserServer)
	simAna     = types.NewJID("5511988887777", types.DefaultUserServer)
	simMae     = types.NewJID("5511977776666", types.DefaultUserServer)
	simBeto    = types.NewJID("5521977776666", types.DefaultUserServer)
	simCarla   = types.NewJID("5531966665555", types.DefaultUserServer)
	simCarlaL  = types.NewJID("200000000000002", types.HiddenUserServer)
	simLoja    = types.NewJID("551130303030", types.DefaultUserServer)
	simUnknown = types.NewJID("5541955554444", types.DefaultUserServer)
	simFamilia = types.NewJID("120363000000000001", types.GroupServer)
	simCondo   = types.NewJID("120363000000000003", types.GroupServer)
	simTrab    = types.NewJID("120363000000000002", types.GroupServer)
)

// simThumb gera um JPEG pequeno (degradê) para as miniaturas embutidas.
func simThumb(w, h int, a, b color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			t := float64(x+y) / float64(w+h)
			img.Set(x, y, color.RGBA{
				R: uint8(float64(a.R)*(1-t) + float64(b.R)*t), G: uint8(float64(a.G)*(1-t) + float64(b.G)*t),
				B: uint8(float64(a.B)*(1-t) + float64(b.B)*t), A: 255})
		}
	}
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 70})
	return buf.Bytes()
}

func simLive(chat, sender types.JID, id string, ts time.Time, raw *waE2E.Message, push string) *events.Message {
	fromMe := sender.User == simMe.User || sender.User == simMeLID.User
	evt := &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: chat, Sender: sender, IsFromMe: fromMe, IsGroup: chat.Server == types.GroupServer},
			ID:            id, Timestamp: ts, PushName: push,
		},
		RawMessage: raw,
	}
	return evt.UnwrapRaw()
}

func sTxt(s string) *waE2E.Message { return &waE2E.Message{Conversation: proto.String(s)} }

func sKey(chat types.JID, id string, fromMe bool, part types.JID) *waCommon.MessageKey {
	k := &waCommon.MessageKey{RemoteJID: proto.String(chat.String()), ID: proto.String(id), FromMe: proto.Bool(fromMe)}
	if !part.IsEmpty() {
		k.Participant = proto.String(part.String())
	}
	return k
}

func sleepOr(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func sha256Name(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

// simHistory monta o bloco do histórico; devolve também o ID de uma mensagem minha para a Mãe.
func simHistory(now time.Time) (*waHistorySync.HistorySync, string) {
	day := 24 * time.Hour
	thumb := simThumb(96, 72, color.RGBA{30, 120, 200, 255}, color.RGBA{240, 200, 80, 255})
	var idn int
	msg := func(chat, sender types.JID, ts time.Time, m *waE2E.Message, st waWeb.WebMessageInfo_Status) *waHistorySync.HistorySyncMsg {
		idn++
		fromMe := sender.User == simMe.User
		k := sKey(chat, fmt.Sprintf("HIST%04d", idn), fromMe, types.EmptyJID)
		if chat.Server == types.GroupServer && !fromMe {
			k.Participant = proto.String(sender.String())
		}
		w := &waWeb.WebMessageInfo{Key: k, MessageTimestamp: proto.Uint64(uint64(ts.Unix())), Message: m}
		if fromMe {
			w.Status = st.Enum()
		}
		return &waHistorySync.HistorySyncMsg{Message: w}
	}
	rd := waWeb.WebMessageInfo_READ
	dv := waWeb.WebMessageInfo_DELIVERY_ACK
	// conversas com a mais nova primeiro (como o WhatsApp manda)
	rev := func(ms []*waHistorySync.HistorySyncMsg) []*waHistorySync.HistorySyncMsg {
		for i, j := 0, len(ms)-1; i < j; i, j = i+1, j-1 {
			ms[i], ms[j] = ms[j], ms[i]
		}
		return ms
	}
	var ana []*waHistorySync.HistorySyncMsg
	t0 := now.Add(-3 * day).Add(-2 * time.Hour)
	lines := []struct {
		me bool
		t  string
	}{
		{false, "Bom dia! Tudo certo para sábado?"}, {true, "Tudo! Levo o bolo 🎂"}, {false, "Perfeito"},
		{true, "Que horas mesmo?"}, {false, "Às 15h, lá em casa"}, {true, "Combinado"},
	}
	for i, l := range lines {
		s := simAna
		if l.me {
			s = simMe
		}
		ana = append(ana, msg(simAna, s, t0.Add(time.Duration(i)*7*time.Minute), sTxt(l.t), rd))
	}
	ana = append(ana, msg(simAna, simAna, now.Add(-day).Add(-3*time.Hour), &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
		Mimetype: proto.String("image/jpeg"), Caption: proto.String("A vista daqui"), Width: proto.Uint32(1600), Height: proto.Uint32(1200),
		JPEGThumbnail: thumb, MediaKey: bytes.Repeat([]byte{1}, 32), DirectPath: proto.String("/sim/1")}}, rd))
	ana = append(ana, msg(simAna, simMe, now.Add(-day).Add(-2*time.Hour), sTxt("Que lindo!"), rd))

	var fam []*waHistorySync.HistorySyncMsg
	f0 := now.Add(-2 * day)
	stub := msg(simFamilia, simMae, f0.Add(-time.Hour), nil, rd)
	stub.Message.Message = nil
	stub.Message.MessageStubType = waWeb.WebMessageInfo_GROUP_PARTICIPANT_ADD.Enum()
	stub.Message.MessageStubParameters = []string{simCarla.String()}
	fam = append(fam, stub)
	fam = append(fam, msg(simFamilia, simMae, f0, sTxt("Gente, almoço de domingo confirmado?"), rd))
	fam = append(fam, msg(simFamilia, simBeto, f0.Add(5*time.Minute), sTxt("Confirmado aqui"), rd))
	fam = append(fam, msg(simFamilia, simCarlaL, f0.Add(9*time.Minute), sTxt("Eu levo a sobremesa"), rd))
	fam = append(fam, msg(simFamilia, simMe, f0.Add(12*time.Minute), sTxt("Vou também 👍"), rd))
	poll := msg(simFamilia, simMae, f0.Add(20*time.Minute), &waE2E.Message{PollCreationMessage: &waE2E.PollCreationMessage{
		Name: proto.String("Que horas?"), SelectableOptionsCount: proto.Uint32(1),
		Options: []*waE2E.PollCreationMessage_Option{{OptionName: proto.String("12h")}, {OptionName: proto.String("13h")}}}}, rd)
	h12 := sha256Name("12h")
	poll.Message.PollUpdates = []*waWeb.PollUpdate{
		{PollUpdateMessageKey: sKey(simFamilia, "pv1", false, simBeto), Vote: &waE2E.PollVoteMessage{SelectedOptions: [][]byte{h12}}},
		{PollUpdateMessageKey: sKey(simFamilia, "pv2", true, types.EmptyJID), Vote: &waE2E.PollVoteMessage{SelectedOptions: [][]byte{h12}}},
	}
	fam = append(fam, poll)

	var mae []*waHistorySync.HistorySyncMsg
	mae = append(mae, msg(simMae, simMe, now.Add(-5*time.Hour), sTxt("Mãe, chego às 19h"), dv))
	mae = append(mae, msg(simMae, simMae, now.Add(-4*time.Hour), sTxt("Tá bom filho"), rd))
	mae = append(mae, msg(simMae, simMae, now.Add(-4*time.Hour+time.Minute), sTxt("Traz pão"), rd))

	var condo []*waHistorySync.HistorySyncMsg
	for i := 0; i < 12; i++ {
		s := types.NewJID(fmt.Sprintf("55119400000%02d", i), types.DefaultUserServer)
		condo = append(condo, msg(simCondo, s, now.Add(-10*time.Hour+time.Duration(i)*time.Minute), sTxt(fmt.Sprintf("Aviso %d da administração", i+1)), rd))
	}
	loja := []*waHistorySync.HistorySyncMsg{msg(simLoja, simLoja, now.Add(-6*day), sTxt("Seu pedido foi enviado"), rd)}
	status := []*waHistorySync.HistorySyncMsg{msg(types.StatusBroadcastJID, simAna, now.Add(-time.Hour), sTxt("status"), rd)}

	maeMine := mae[0].Message.Key.GetID()
	return &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_INITIAL_BOOTSTRAP.Enum(),
		PhoneNumberToLidMappings: []*waHistorySync.PhoneNumberToLIDMapping{
			{PnJID: proto.String(simCarla.String()), LidJID: proto.String(simCarlaL.String())},
		},
		Conversations: []*waHistorySync.Conversation{
			{ID: proto.String(simAna.String()), Messages: rev(ana), Pinned: proto.Uint32(uint32(now.Unix()))},
			{ID: proto.String(simFamilia.String()), Name: proto.String("Família Andrade"), Messages: rev(fam)},
			{ID: proto.String(simMae.String()), Messages: rev(mae), UnreadCount: proto.Uint32(2)},
			{ID: proto.String(simCondo.String()), Name: proto.String("Condomínio Jardim"), Messages: rev(condo), UnreadCount: proto.Uint32(12),
				MuteEndTime: proto.Uint64(uint64(now.Add(7 * day).UnixMilli()))},
			{ID: proto.String(simLoja.String()), DisplayName: proto.String("Loja do Bairro"), Messages: loja, Archived: proto.Bool(true)},
			{ID: proto.String(types.StatusBroadcastJID.String()), Messages: status},
		},
	}, maeMine
}

// runScript injeta o roteiro. Cada fase espera um pouco para a interface acompanhar.
func runScript(ctx context.Context, c *wa.Client, stress func(context.Context)) {
	step := 120 * time.Millisecond
	// 1. pareamento concluído
	me := simMe
	me.Device = 1
	c.InjectForTest(&events.PairSuccess{ID: me, LID: simMeLID, Platform: "android"})
	c.InjectForTest(&events.Connected{})
	if !sleepOr(ctx, step) {
		return
	}
	// 2. histórico
	now := time.Now()
	hist, maeMine := simHistory(now)
	c.InjectForTest(&events.HistorySync{Data: hist})
	c.InjectForTest(&events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_PUSH_NAME.Enum(),
		Pushnames: []*waHistorySync.Pushname{{ID: proto.String(simUnknown.String()), Pushname: proto.String("Fulano")},
			{ID: proto.String("5511940000003@s.whatsapp.net"), Pushname: proto.String("Síndico")}},
	}})
	c.InjectForTest(&events.OfflineSyncPreview{Total: 0})
	if !sleepOr(ctx, step) {
		return
	}
	c.EndSyncForTest()

	// 3. mensagens ao vivo de vários tipos
	thumb := simThumb(96, 64, color.RGBA{200, 60, 90, 255}, color.RGBA{60, 30, 160, 255})
	vthumb := simThumb(96, 54, color.RGBA{10, 10, 10, 255}, color.RGBA{90, 160, 90, 255})
	mk := bytes.Repeat([]byte{2}, 32)
	base := now.Add(-25 * time.Minute)
	at := func(m int) time.Time { return base.Add(time.Duration(m) * time.Minute) }
	ana := func(m int, id string, msg *waE2E.Message) *events.Message {
		return simLive(simAna, simAna, id, at(m), msg, "Aninha")
	}
	wave := make([]byte, 64)
	for i := range wave {
		wave[i] = byte(20 + (i*37)%80)
	}
	evs := []any{
		simLive(simAna, simMe, "LMe1", at(0), &waE2E.Message{DeviceSentMessage: &waE2E.DeviceSentMessage{
			DestinationJID: proto.String(simAna.String()), Message: sTxt("Já saiu de casa?")}}, ""),
		ana(1, "L1", sTxt("Saindo agora!")),
		ana(2, "L2", &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Mimetype: proto.String("image/jpeg"), Caption: proto.String("Olha o trânsito"),
			Width: proto.Uint32(1280), Height: proto.Uint32(853), JPEGThumbnail: thumb, MediaKey: mk, DirectPath: proto.String("/sim/2"),
			ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("LMe1"), Participant: proto.String(simMe.String()), QuotedMessage: sTxt("Já saiu de casa?")}}}),
		ana(3, "L3", &waE2E.Message{AudioMessage: &waE2E.AudioMessage{Mimetype: proto.String("audio/ogg; codecs=opus"), PTT: proto.Bool(true),
			Seconds: proto.Uint32(7), Waveform: wave, MediaKey: mk, DirectPath: proto.String("/sim/3")}}),
		ana(4, "L4", &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{FileName: proto.String("ingressos.pdf"), Mimetype: proto.String("application/pdf"),
			FileLength: proto.Uint64(248000), PageCount: proto.Uint32(2), MediaKey: mk, DirectPath: proto.String("/sim/4")}}),
		ana(5, "L5", &waE2E.Message{LocationMessage: &waE2E.LocationMessage{DegreesLatitude: proto.Float64(-23.5614), DegreesLongitude: proto.Float64(-46.6559),
			Name: proto.String("MASP"), Address: proto.String("Av. Paulista, 1578")}}),
		ana(6, "L6", &waE2E.Message{ContactMessage: &waE2E.ContactMessage{DisplayName: proto.String("Pedro Lima"),
			Vcard: proto.String("BEGIN:VCARD\nVERSION:3.0\nFN:Pedro Lima\nTEL;type=CELL;waid=5511955551234:+55 11 95555-1234\nEND:VCARD")}}),
		ana(7, "L7", &waE2E.Message{VideoMessage: &waE2E.VideoMessage{Mimetype: proto.String("video/mp4"), Seconds: proto.Uint32(14),
			Width: proto.Uint32(1280), Height: proto.Uint32(720), JPEGThumbnail: vthumb, MediaKey: mk, DirectPath: proto.String("/sim/7"),
			Caption: proto.String("Chegando")}}),
		ana(8, "L8", &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("Vê isso: https://exemplo.com.br/evento"),
			MatchedText: proto.String("https://exemplo.com.br/evento"), Title: proto.String("Evento no sábado"), Description: proto.String("Ingressos à venda"),
			JPEGThumbnail: thumb}}),
		ana(9, "L9", sTxt("Mensagem com erro de digitaçao")),
		ana(10, "L9E", &waE2E.Message{EditedMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
			Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), Key: sKey(simAna, "L9", false, types.EmptyJID), EditedMessage: sTxt("Mensagem com erro de digitação")}}}}),
		ana(10, "L10", sTxt("isso eu vou apagar")),
		ana(11, "L10X", &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_REVOKE.Enum(), Key: sKey(simAna, "L10", false, types.EmptyJID)}}),
		ana(11, "L11", &waE2E.Message{StickerMessage: &waE2E.StickerMessage{Mimetype: proto.String("image/webp"), Width: proto.Uint32(512), Height: proto.Uint32(512),
			MediaKey: mk, DirectPath: proto.String("/sim/11")}}),
		simLive(simAna, simMe, "LMe2", at(12), &waE2E.Message{DeviceSentMessage: &waE2E.DeviceSentMessage{
			DestinationJID: proto.String(simAna.String()), Message: &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
				Text: proto.String("Te espero na entrada"), ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("L5"),
					Participant: proto.String(simAna.String()), QuotedMessage: &waE2E.Message{LocationMessage: &waE2E.LocationMessage{Name: proto.String("MASP")}}}}}}}, ""),
		simLive(simAna, simAna, "L12", at(13), &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{
			Key: sKey(simAna, "LMe2", true, types.EmptyJID), Text: proto.String("❤️")}}, "Aninha"),
		ana(14, "L13", sTxt("Beleza, já chego!")),

		// grupo
		simLive(simFamilia, simBeto, "F1", at(15), sTxt("Alguém passa no mercado?"), "Beto"),
		simLive(simFamilia, simCarlaL, "F2", at(16), sTxt("Eu passo"), "Carla"),
		simLive(simFamilia, simMae, "F3", at(17), &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("Obrigada, Carla! Traz refrigerante"),
			ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("F2"), Participant: proto.String(simCarlaL.String()), QuotedMessage: sTxt("Eu passo"),
				MentionedJID: []string{simCarlaL.String()}}}}, "Rosa"),
		simLive(simFamilia, simUnknown, "F4", at(18), sTxt("Oi, sou o Fulano, amigo do Beto"), "Fulano"),
		simLive(simFamilia, simMe, "F5", at(19), sTxt("Bem-vindo!"), ""),

		// número desconhecido e grupo novo
		simLive(simUnknown, simUnknown, "U1", at(20), sTxt("Oi, peguei seu número com o Beto"), "Fulano"),
		&events.JoinedGroup{Type: "new", Sender: &simBeto, GroupInfo: types.GroupInfo{JID: simTrab, GroupName: types.GroupName{Name: "Trabalho"}}},
		&events.CallOffer{BasicCallMeta: types.BasicCallMeta{From: simMae, CallID: "simcall", Timestamp: at(21)}},
		&events.CallTerminate{BasicCallMeta: types.BasicCallMeta{From: simMae, CallID: "simcall"}},
	}
	for _, e := range evs {
		c.InjectForTest(e)
	}
	if !sleepOr(ctx, step) {
		return
	}
	// envio sem rede: fica com erro (tique vermelho)
	_ = c.SendText(simAna.String(), "Esta não saiu (sem conexão)", model.SendOpts{})

	// 4. recibos das minhas mensagens
	rc := func(chat, from types.JID, typ types.ReceiptType, ids ...string) *events.Receipt {
		return &events.Receipt{MessageSource: types.MessageSource{Chat: chat, Sender: from, IsGroup: chat.Server == types.GroupServer},
			MessageIDs: ids, Type: typ, Timestamp: time.Now()}
	}
	c.InjectForTest(rc(simAna, simAna, types.ReceiptTypeDelivered, "LMe1", "LMe2"))
	c.InjectForTest(rc(simAna, simAna, types.ReceiptTypeRead, "LMe1"))
	c.InjectForTest(rc(simFamilia, simBeto, types.ReceiptTypeDelivered, "F5"))
	c.InjectForTest(rc(simMae, simMae, types.ReceiptTypeDelivered, maeMine))
	c.InjectForTest(&events.Presence{From: simAna})
	if !sleepOr(ctx, step) {
		return
	}
	// 5. digitando
	c.InjectForTest(&events.ChatPresence{MessageSource: types.MessageSource{Chat: simAna, Sender: simAna}, State: types.ChatPresenceComposing})
	c.InjectForTest(&events.ChatPresence{MessageSource: types.MessageSource{Chat: simFamilia, Sender: simBeto, IsGroup: true},
		State: types.ChatPresenceComposing, Media: types.ChatPresenceMediaAudio})
	if stress != nil {
		stress(ctx)
		return
	}
	<-ctx.Done()
}
