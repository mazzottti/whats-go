package wa

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"whats-go/internal/i18n"
	"whats-go/internal/model"
)

// Mensagens temporárias: o temporizador de cada conversa fica no store do app, chave
// "eph:<jid>", valor "<segundos>:<unix da mudança>". Só mudanças mais novas sobrescrevem.

const ephKeyPrefix = "eph:"

type ephVal struct {
	secs uint32
	ts   int64
}

func parseEph(s string) (ephVal, bool) {
	a, b, ok := strings.Cut(s, ":")
	if !ok {
		return ephVal{}, false
	}
	secs, err1 := strconv.ParseUint(a, 10, 32)
	ts, err2 := strconv.ParseInt(b, 10, 64)
	if err1 != nil || err2 != nil {
		return ephVal{}, false
	}
	return ephVal{uint32(secs), ts}, true
}

// ephemeral devolve o temporizador conhecido da conversa.
func (c *Client) ephemeral(jid string) ephVal {
	if v, ok := c.x.eph.Get(jid); ok {
		return v
	}
	v, _ := parseEph(c.setting(ephKeyPrefix + jid))
	c.x.eph.Put(jid, v)
	return v
}

func (c *Client) ephemeralSecs(jid string) int { return int(c.ephemeral(jid).secs) }

// noteEphemeral registra o temporizador se a informação for mais nova que a guardada.
// explicit = veio de uma mudança declarada (aviso de grupo, mensagem de protocolo, ação local):
// pode desligar. Indícios (Expiration de mensagens) só ligam/trocam.
func (c *Client) noteEphemeral(jid string, secs uint32, ts int64, explicit bool) {
	if jid == "" {
		return
	}
	if secs == 0 && !explicit {
		return
	}
	cur := c.ephemeral(jid)
	if cur.secs == secs || ts < cur.ts {
		if cur.secs == secs && ts > cur.ts && explicit {
			// mesma duração: só avança a data
			c.saveEph(jid, ephVal{secs, ts})
		}
		return
	}
	c.saveEph(jid, ephVal{secs, ts})
}

func (c *Client) saveEph(jid string, v ephVal) {
	c.x.eph.Put(jid, v)
	if err := c.store.SetSetting(ephKeyPrefix+jid, fmt.Sprintf("%d:%d", v.secs, v.ts)); err != nil {
		c.log.Warnf("gravando temporizador de %s: %v", jid, err)
	}
}

// noteGroupEphemeral registra o temporizador informado por GetGroupInfo/GetJoinedGroups.
func (c *Client) noteGroupEphemeral(jid string, gi *types.GroupInfo) {
	if gi == nil {
		return
	}
	secs := uint32(0)
	if gi.IsEphemeral {
		secs = gi.DisappearingTimer
	}
	// estado atual do servidor: vale como mudança explícita "agora"
	cur := c.ephemeral(jid)
	if cur.secs != secs {
		c.saveEph(jid, ephVal{secs, max(cur.ts, time.Now().Unix())})
	}
}

// trackEphemeralFromMessage atualiza o temporizador com mensagens recebidas ao vivo.
func (c *Client) trackEphemeralFromMessage(evt *events.Message) {
	msg := evt.Message
	if msg == nil {
		return
	}
	chat, _ := chatAndSender(&evt.Info, c)
	ts := evt.Info.Timestamp.Unix()
	if pm := msg.GetProtocolMessage(); pm != nil {
		if pm.GetType() == waE2E.ProtocolMessage_EPHEMERAL_SETTING {
			if st := pm.GetEphemeralSettingTimestamp(); st > 0 {
				ts = st
			}
			c.noteEphemeral(chat.String(), pm.GetEphemeralExpiration(), ts, true)
		}
		return
	}
	if ci := contextOf(msg); ci != nil && ci.GetExpiration() > 0 {
		if st := ci.GetEphemeralSettingTimestamp(); st > 0 {
			ts = st
		}
		c.noteEphemeral(chat.String(), ci.GetExpiration(), ts, false)
	}
}

// withExpiration põe o temporizador da conversa no ContextInfo do conteúdo (criando-o se preciso).
// Texto simples vira ExtendedTextMessage, que é onde o ContextInfo de texto mora.
func (c *Client) withExpiration(chat types.JID, msg *waE2E.Message) *waE2E.Message {
	if msg == nil || chat.Server == types.BroadcastServer || chat.Server == types.NewsletterServer {
		return msg
	}
	v := c.ephemeral(chat.String())
	if v.secs == 0 {
		return msg
	}
	if in := viewOnceInner(msg); in != nil {
		applyExpiration(in, v.secs, v.ts) // o ContextInfo mora no conteúdo, dentro do invólucro
		return msg
	}
	return applyExpiration(msg, v.secs, v.ts)
}

func applyExpiration(msg *waE2E.Message, secs uint32, ts int64) *waE2E.Message {
	if msg.Conversation != nil {
		msg = &waE2E.Message{
			ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: msg.Conversation},
			MessageContextInfo:  msg.MessageContextInfo,
		}
	}
	set := func(ci *waE2E.ContextInfo) {
		ci.Expiration = proto.Uint32(secs)
		if ts > 0 {
			ci.EphemeralSettingTimestamp = proto.Int64(ts)
		}
	}
	msg.ProtoReflect().Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		if fd.Kind() != protoreflect.MessageKind || ignoredFields[fd.Name()] {
			return true
		}
		sub := v.Message()
		cfd := sub.Descriptor().Fields().ByName("contextInfo")
		if cfd == nil || cfd.Message() == nil || cfd.Message().FullName() != (&waE2E.ContextInfo{}).ProtoReflect().Descriptor().FullName() {
			return true
		}
		ci, ok := sub.Mutable(cfd).Message().Interface().(*waE2E.ContextInfo)
		if !ok {
			return true
		}
		set(ci)
		return false
	})
	return msg
}

// sendHook observa o proto final enviado por sendStored (só para testes).
var sendHook atomic.Pointer[func(types.JID, *waE2E.Message)]

func observeSend(chat types.JID, msg *waE2E.Message) {
	if f := sendHook.Load(); f != nil {
		(*f)(chat, msg)
	}
}

var validTimers = map[int]bool{0: true, 86400: true, 604800: true, 7776000: true}

// SetEphemeral liga/desliga as mensagens temporárias da conversa.
func (c *Client) SetEphemeral(ctx context.Context, chatJID string, seconds int) error {
	if !validTimers[seconds] {
		return errors.New(i18n.T("duração inválida: use 0, 24 horas, 7 dias ou 90 dias"))
	}
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	switch chat.Server {
	case types.DefaultUserServer, types.HiddenUserServer, types.GroupServer:
	default:
		return errors.New(i18n.T("esta conversa não aceita mensagens temporárias"))
	}
	cli, err := c.readyWA()
	if err != nil {
		return err
	}
	ctx, cancel := c.ctxOp(ctx, 30*time.Second)
	defer cancel()
	now := time.Now()
	if err := cli.SetDisappearingTimer(ctx, chat, time.Duration(seconds)*time.Second, now); err != nil {
		return ptErr("alterando mensagens temporárias", err)
	}
	jid := chat.String()
	c.saveEph(jid, ephVal{uint32(seconds), now.Unix()})
	if chat.Server != types.GroupServer {
		// em grupos o servidor devolve o aviso (events.GroupInfo), que vira mensagem de sistema
		text := fmt.Sprintf("%s desativou as mensagens temporárias", "Você")
		if seconds > 0 {
			text = fmt.Sprintf("%s ativou as mensagens temporárias (%s)", "Você", humanDuration(int64(seconds)))
		}
		c.storeNew(&model.Message{
			ChatJID: jid, ID: fmt.Sprintf("sys-eph-%d", now.UnixNano()), SenderJID: c.SelfJID(),
			FromMe: true, TS: now.Unix(), Type: model.TypeSystem, Text: text,
		}, false, true)
	} else {
		c.emit(evChat(jid))
	}
	return nil
}

// buildClearChat monta o patch "limpar conversa" (a whatsmeow não traz helper; índice e versão
// iguais aos do WhatsApp Web: [clearChat, jid, apagar favoritas, apagar mídia]).
func buildClearChat(chat types.JID, ts time.Time, c *Client) appstate.PatchInfo {
	_, key := c.lastKey(chat)
	if ts.IsZero() {
		ts = time.Now()
	}
	rng := &waSyncAction.SyncActionMessageRange{LastMessageTimestamp: proto.Int64(ts.Unix())}
	if key != nil {
		rng.Messages = []*waSyncAction.SyncActionMessage{{Key: key, Timestamp: proto.Int64(ts.Unix())}}
	}
	return appstate.PatchInfo{
		Type: appstate.WAPatchRegularHigh,
		Mutations: []appstate.MutationInfo{{
			Index:   []string{appstate.IndexClearChat, chat.String(), "1", "0"},
			Version: 6,
			Value:   &waSyncAction.SyncActionValue{ClearChatAction: &waSyncAction.ClearChatAction{MessageRange: rng}},
		}},
	}
}

// ClearChat apaga as mensagens da conversa aqui e nos outros aparelhos (a conversa fica).
func (c *Client) ClearChat(ctx context.Context, chatJID string) error {
	chat, err := c.chatJID(chatJID)
	if err != nil {
		return err
	}
	cli, err := c.readyWA()
	if err != nil {
		return err
	}
	ts, _ := c.lastKey(chat)
	ctx, cancel := c.ctxOp(ctx, 60*time.Second)
	defer cancel()
	if err := cli.SendAppState(ctx, buildClearChat(chat, ts, c)); err != nil {
		return ptErr("limpando a conversa", err)
	}
	if err := c.store.ClearChat(chat.String()); err != nil {
		return err
	}
	c.emit(evChat(chat.String()))
	return nil
}
