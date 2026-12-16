package main

// Carga do teste de memória (--simulate --stress=DURAÇÃO): centenas de conversas com foto de
// perfil e histórico, e depois um fluxo contínuo de eventos da whatsmeow pelo caminho real
// (mensagens de vários tipos, recibos, presença, "digitando"), no ritmo de uma conta movimentada.
// A interface (ui/stress.go) abre/fecha conversas e rola a lista enquanto isso.
//
// WM_STRESS_OFF="msgs,receipts,presence,typing" desliga tipos de evento (isolar por eliminação).

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"whats-go/internal/media"
	"whats-go/internal/store"
	"whats-go/internal/wa"
)

const (
	stressChats   = 300 // conversas (1 em 5 é grupo)
	stressAvatars = 240 // quantas têm foto de perfil
	stressHist    = 60  // mensagens de histórico por conversa
)

func stressJID(i int) types.JID {
	if i%5 == 0 {
		return types.NewJID(fmt.Sprintf("1203630000%08d", i), types.GroupServer)
	}
	return types.NewJID(fmt.Sprintf("55119%08d", i), types.DefaultUserServer)
}

func stressMember(i, k int) types.JID {
	return types.NewJID(fmt.Sprintf("55219%04d%04d", i, k), types.DefaultUserServer)
}

// stressAvatar gera uma foto de perfil como as que o WhatsApp entrega (JPEG 96×96).
func stressAvatar(i int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 96, 96))
	r := rand.New(rand.NewSource(int64(i)))
	c1 := color.RGBA{uint8(r.Intn(255)), uint8(r.Intn(255)), uint8(r.Intn(255)), 255}
	for y := 0; y < 96; y++ {
		for x := 0; x < 96; x++ {
			n := uint8(r.Intn(40))
			img.Set(x, y, color.RGBA{c1.R/2 + uint8(x) + n, c1.G/2 + uint8(y) + n, c1.B/2 + n, 255})
		}
	}
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80})
	return buf.Bytes()
}

// stressSetup injeta o histórico das conversas e grava as fotos de perfil.
func stressSetup(c *wa.Client, st *store.Store, tools *media.Tools) {
	now := time.Now()
	thumb := simThumb(96, 72, color.RGBA{30, 120, 200, 255}, color.RGBA{240, 200, 80, 255})
	var convs []*waHistorySync.Conversation
	for i := 1; i <= stressChats; i++ {
		chat := stressJID(i)
		if chat.Server == types.DefaultUserServer {
			_ = c.PutContactForTest(chat.String(), fmt.Sprintf("Contato %d da Silva", i), fmt.Sprintf("C%d", i))
		}
		var ms []*waHistorySync.HistorySyncMsg
		for k := stressHist - 1; k >= 0; k-- { // mais nova primeiro
			ts := now.Add(-time.Duration(i)*time.Hour - time.Duration(k)*7*time.Minute)
			fromMe := k%3 == 0
			id := fmt.Sprintf("SH%04d_%03d", i, k)
			key := sKey(chat, id, fromMe, types.EmptyJID)
			if chat.Server == types.GroupServer && !fromMe {
				key.Participant = proto.String(stressMember(i, k%7).String())
			}
			var m *waE2E.Message
			switch k % 11 {
			case 4:
				m = &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Mimetype: proto.String("image/jpeg"), Caption: proto.String("foto"),
					Width: proto.Uint32(1280), Height: proto.Uint32(960), JPEGThumbnail: thumb, MediaKey: bytes.Repeat([]byte{1}, 32),
					DirectPath: proto.String("/sim/x")}}
			case 7:
				m = &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
					Text: proto.String(fmt.Sprintf("Resposta %d com *negrito* e um link https://exemplo.com/%d", k, k))}}
			default:
				m = sTxt(fmt.Sprintf("Mensagem %d da conversa %d — %s", k, i, strings.Repeat("texto ", 1+k%9)))
			}
			w := &waWeb.WebMessageInfo{Key: key, MessageTimestamp: proto.Uint64(uint64(ts.Unix())), Message: m}
			if fromMe {
				w.Status = waWeb.WebMessageInfo_READ.Enum()
			}
			ms = append(ms, &waHistorySync.HistorySyncMsg{Message: w})
		}
		conv := &waHistorySync.Conversation{ID: proto.String(chat.String()), Messages: ms}
		if chat.Server == types.GroupServer {
			conv.Name = proto.String(fmt.Sprintf("Grupo %d", i))
		}
		if i%4 == 0 {
			conv.UnreadCount = proto.Uint32(uint32(i % 9))
		}
		convs = append(convs, conv)
	}
	c.InjectForTest(&events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_RECENT.Enum(), Conversations: convs}})
	for i := 1; i <= stressAvatars; i++ {
		jid := stressJID(i).String()
		p := tools.AvatarPath(jid)
		if os.MkdirAll(filepath.Dir(p), 0o700) == nil && os.WriteFile(p, stressAvatar(i), 0o600) == nil {
			_ = st.SetChatAvatar(jid, p)
		}
	}
	c.EndSyncForTest()
}

// stressEvents injeta eventos (~20/s) por dur; depois fica quieto (a interface mede o que
// sobra quando a enxurrada para).
func stressEvents(ctx context.Context, c *wa.Client, dur time.Duration) {
	t0 := time.Now()
	off := map[string]bool{}
	for _, k := range strings.Split(os.Getenv("WM_STRESS_OFF"), ",") {
		off[strings.TrimSpace(k)] = true
	}
	r := rand.New(rand.NewSource(7))
	thumb := simThumb(96, 64, color.RGBA{200, 60, 90, 255}, color.RGBA{60, 30, 160, 255})
	var mine []string // minhas mensagens recentes (para recibos)
	pick := func() (int, types.JID) {
		// conversas movimentadas são poucas: metade dos eventos cai nas 20 primeiras
		i := 1 + r.Intn(20)
		if r.Intn(2) == 0 {
			i = 1 + r.Intn(stressChats)
		}
		return i, stressJID(i)
	}
	for n := 0; ; n++ {
		if !sleepOr(ctx, 50*time.Millisecond) || time.Since(t0) > dur {
			return
		}
		i, chat := pick()
		sender := chat
		if chat.Server == types.GroupServer {
			sender = stressMember(i, r.Intn(7))
		}
		switch n % 10 {
		case 0, 5: // mensagem nova
			if off["msgs"] {
				continue
			}
			id := fmt.Sprintf("SL%07d", n)
			var m *waE2E.Message
			switch r.Intn(6) {
			case 0:
				m = &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Mimetype: proto.String("image/jpeg"), Caption: proto.String("olha"),
					Width: proto.Uint32(1280), Height: proto.Uint32(853), JPEGThumbnail: thumb, MediaKey: bytes.Repeat([]byte{2}, 32),
					DirectPath: proto.String("/sim/live")}}
			case 1: // minha, enviada pelo celular
				mine = append(mine, chat.String()+"|"+id)
				if len(mine) > 50 {
					mine = mine[1:]
				}
				c.InjectForTest(simLive(chat, simMe, id, time.Now(), &waE2E.Message{DeviceSentMessage: &waE2E.DeviceSentMessage{
					DestinationJID: proto.String(chat.String()), Message: sTxt("indo aí " + id)}}, ""))
				continue
			default:
				m = sTxt(fmt.Sprintf("ao vivo %d %s", n, strings.Repeat("bla ", r.Intn(30))))
			}
			c.InjectForTest(simLive(chat, sender, id, time.Now(), m, fmt.Sprintf("P%d", i)))
		case 1, 6: // recibos das minhas
			if off["receipts"] || len(mine) == 0 {
				continue
			}
			p := strings.SplitN(mine[r.Intn(len(mine))], "|", 2)
			cj, _ := types.ParseJID(p[0])
			from := cj
			if cj.Server == types.GroupServer {
				from = stressMember(i, r.Intn(7))
			}
			typ := types.ReceiptTypeDelivered
			if r.Intn(2) == 0 {
				typ = types.ReceiptTypeRead
			}
			c.InjectForTest(&events.Receipt{MessageSource: types.MessageSource{Chat: cj, Sender: from, IsGroup: cj.Server == types.GroupServer},
				MessageIDs: []string{p[1]}, Type: typ, Timestamp: time.Now()})
		case 2, 3, 7, 8: // presença
			if off["presence"] || chat.Server == types.GroupServer {
				continue
			}
			c.InjectForTest(&events.Presence{From: chat, Unavailable: r.Intn(2) == 0, LastSeen: time.Now()})
		default: // digitando
			if off["typing"] {
				continue
			}
			c.InjectForTest(&events.ChatPresence{MessageSource: types.MessageSource{Chat: chat, Sender: sender, IsGroup: chat.Server == types.GroupServer},
				State: types.ChatPresenceComposing})
		}
	}
}
