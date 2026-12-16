// wacli é um utilitário mínimo de linha de comando para validar o pacote wa sem interface:
// conecta, mostra o QR no terminal, registra eventos e aceita comandos pelo stdin.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mdp/qrterminal/v3"
	waLog "go.mau.fi/whatsmeow/util/log"

	"whats-go/internal/model"
	"whats-go/internal/store"
	"whats-go/internal/wa"
)

func defaultDataDir() string {
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, model.DataDir)
}

func main() {
	dataDir := flag.String("data", defaultDataDir(), "pasta de dados (sessão e banco)")
	logLevel := flag.String("log", "WARN", "nível de log da whatsmeow: DEBUG, INFO, WARN, ERROR")
	flag.Parse()

	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		fatal(err)
	}
	fmt.Fprintf(os.Stderr, "pasta de dados: %s\n", *dataDir)
	st, err := store.Open(filepath.Join(*dataDir, "app.db"))
	if err != nil {
		fatal(err)
	}
	defer st.Close()

	cli, err := wa.New(wa.Config{
		DataDir: *dataDir,
		Store:   st,
		Log:     waLog.Stdout("wa", strings.ToUpper(*logLevel), true),
	})
	if err != nil {
		fatal(err)
	}
	cli.Subscribe(func(e model.Event) { logEvent(cli, e) })

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := cli.Start(ctx); err != nil {
		fatal(err)
	}

	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(os.Stdin)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	fmt.Fprintln(os.Stderr, "comandos: chats | msgs <jid> [n] | send <jid> <texto> | dl <jid> <id> | ativo | inativo | sair")
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case line, ok := <-lines:
			if !ok {
				// stdin fechado: continua conectado até receber sinal
				lines = nil
				continue
			}
			if !command(ctx, cli, st, strings.TrimSpace(line)) {
				break loop
			}
		}
	}
	fmt.Fprintln(os.Stderr, "encerrando...")
	if err := cli.Close(); err != nil {
		fmt.Fprintln(os.Stderr, "fechando sessão:", err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "erro:", err)
	os.Exit(1)
}

func ts(u int64) string { return time.Unix(u, 0).Format("02/01 15:04") }

func logEvent(cli *wa.Client, e model.Event) {
	switch ev := e.(type) {
	case model.EvConn:
		if ev.State == model.ConnQR {
			fmt.Println("Escaneie no celular: WhatsApp > Aparelhos conectados > Conectar um aparelho")
			qrterminal.GenerateHalfBlock(ev.QR, qrterminal.L, os.Stdout)
			return
		}
		fmt.Printf("[conexão] %s %s\n", ev.State, ev.Err)
	case model.EvMessageNew:
		fmt.Printf("[nova] %s %s notificar=%v\n", ev.ChatJID, ev.ID, ev.Notify)
	case model.EvMessageChanged:
		fmt.Printf("[alterada] %s %s apagada=%v\n", ev.ChatJID, ev.ID, ev.Deleted)
	case model.EvChat:
		if ev.Deleted {
			fmt.Printf("[conversa apagada] %s\n", ev.JID)
		}
	case model.EvChatsReset:
		fmt.Println("[lista de conversas recarregada]")
	case model.EvTyping:
		if ev.Typing {
			fmt.Printf("[digitando] %s em %s\n", cli.DisplayName(ev.SenderJID), ev.ChatJID)
		}
	case model.EvPresence:
		fmt.Printf("[presença] %s online=%v\n", cli.DisplayName(ev.JID), ev.Online)
	}
}

// command executa uma linha; false = sair.
func command(ctx context.Context, cli *wa.Client, st *store.Store, line string) bool {
	if line == "" {
		return true
	}
	parts := strings.SplitN(line, " ", 3)
	switch parts[0] {
	case "sair", "quit", "exit":
		return false
	case "ativo", "inativo":
		// simula o foco da janela: ativo = presença disponível (o celular para de notificar)
		cli.SetActive(parts[0] == "ativo")
		fmt.Println("presença:", parts[0])
	case "chats":
		chats, err := st.Chats(false)
		if err != nil {
			fmt.Println("erro:", err)
			return true
		}
		for _, c := range chats {
			flags := ""
			if c.Pinned {
				flags += " [fixada]"
			}
			if c.Unread != 0 {
				flags += fmt.Sprintf(" [%d não lidas]", c.Unread)
			}
			fmt.Printf("%s  %-28s %s  %s%s\n", ts(c.LastTS), c.Name, c.JID, c.LastPreview, flags)
		}
	case "msgs":
		if len(parts) < 2 {
			fmt.Println("uso: msgs <jid> [n]")
			return true
		}
		n := 20
		if len(parts) == 3 {
			if v, err := strconv.Atoi(parts[2]); err == nil && v > 0 {
				n = v
			}
		}
		msgs, err := st.MessagesBefore(parts[1], nil, n)
		if err != nil {
			fmt.Println("erro:", err)
			return true
		}
		for _, m := range msgs {
			who := m.SenderName
			if m.FromMe {
				who = "Você"
			} else if who == "" {
				who = cli.DisplayName(m.SenderJID)
			}
			text := store.Preview(&m)
			fmt.Printf("%s  %s  [%s] %s: %s (st=%d)\n", ts(m.TS), m.ID, m.Type, who, text, m.Status)
		}
	case "send":
		if len(parts) < 3 {
			fmt.Println("uso: send <jid> <texto>")
			return true
		}
		go func() {
			if err := cli.SendText(parts[1], parts[2], model.SendOpts{}); err != nil {
				fmt.Println("erro ao enviar:", err)
			} else {
				fmt.Println("enviada")
			}
		}()
	case "dl":
		if len(parts) < 3 {
			fmt.Println("uso: dl <jid> <id>")
			return true
		}
		go func() {
			dctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
			defer cancel()
			p, err := cli.DownloadMedia(dctx, parts[1], parts[2])
			if err != nil {
				fmt.Println("erro ao baixar:", err)
				return
			}
			fmt.Println("baixado em", p)
		}()
	default:
		fmt.Println("comando desconhecido:", parts[0])
	}
	return true
}
