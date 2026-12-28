// Comando whats-go: cliente leve de WhatsApp para Linux (Whats-Go).
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"whats-go/internal/anim"
	"whats-go/internal/demo"
	"whats-go/internal/i18n"
	"whats-go/internal/media"
	"whats-go/internal/model"
	"whats-go/internal/store"
	"whats-go/internal/ui"
	"whats-go/internal/update"
)

// version é definida no empacotamento (-ldflags "-X main.version=...").
var version = "1.3.0-dev"

func main() {
	env := os.Environ() // antes de o app acrescentar as suas variáveis
	code := run()
	if ui.Restart {
		if exe, err := exec.LookPath(os.Args[0]); err == nil {
			err = syscall.Exec(exe, os.Args, env)
			fmt.Fprintln(os.Stderr, "reiniciar:", err)
		}
	}
	os.Exit(code)
}

func run() int {
	// processo filho de conversão de figurinha Lottie (internal/anim): sai antes do GTK
	if len(os.Args) == 4 && os.Args[1] == anim.ChildArg {
		return anim.ChildMain(os.Args[2], os.Args[3])
	}
	// auxiliar da atualização, chamado pelo pkexec como administrador: também sai antes do GTK
	if len(os.Args) > 1 && os.Args[1] == update.ArgAuxiliar {
		return update.Auxiliar(version, os.Args[2:], os.Stderr)
	}
	var (
		demoMode  = flag.Bool("demo", false, "dados fictícios, sem rede (store em diretório temporário)")
		demoState = flag.String("demo-state", "", "estado simulado no demo: qr, syncing, reconnecting")
		shot      = flag.String("screenshot", "", "grava PNG da janela neste arquivo e sai")
		shotDelay = flag.Duration("shot-delay", 1500*time.Millisecond, "espera antes da captura")
		openChat  = flag.String("open-chat", "", "abre a conversa com este JID ao iniciar")
		dark      = flag.Bool("dark", false, "força o tema escuro")
		bubble    = flag.String("bubble", "", "força a cor do balão enviado nesta execução (blue)")
		light     = flag.Bool("light", false, "força o tema claro")
		selfTest  = flag.Bool("selftest", false, "autoteste: percorre conversas, rola, envia e mede RSS (requer --demo)")
		selfTestU = flag.Bool("selftest-ui", false, "autoteste funcional: executa cada ação da interface e confere o efeito (requer --demo)")
		langFlag  = flag.String("lang", "", "idioma da interface nesta execução: pt ou en")
		checkUpd  = flag.Bool("check-update", false, "procura versão nova, mostra o resultado e sai")
		selfUpd   = flag.Bool("self-update", false, "baixa e instala a versão nova, se houver, e sai")
		helperUpd = flag.Bool(strings.TrimLeft(update.ArgAuxiliar, "-"), false, "uso interno do atualizador: confere e instala, como administrador, os pacotes que o app baixou")
		size      = flag.String("size", "", "tamanho da janela LARGURAxALTURA (ex.: 1280x800)")
		search    = flag.String("shot-search", "", "captura: texto na busca")
		info      = flag.Bool("shot-info", false, "captura: abre o painel de informações")
		scrollUp  = flag.Int("shot-scroll-up", 0, "captura: páginas a rolar para cima")
		menu      = flag.Bool("shot-menu", false, "captura: abre o menu de contexto de uma mensagem")
		archived  = flag.Bool("shot-archived", false, "captura: mostra as arquivadas")
		dialog    = flag.String("shot-dialog", "", "captura: badges, goto-<tipo>, forward, newchat, starred, attach, reply, record, emoji, stickers[-recent|-fav|-top|-recv], typing, viewer, settings[-seção], profile, attach-multi, update[-progress|-install|-error|-nopkg|-about|-latest|-model], newgroup, newgroup-name, join, status, status-view, status-text, invite, pair-phone, pair-code, link, history[-loading|-loaded], tasks, tasks-add, tasks-due, tasks-attach, note, note-edit, event-new, event-invalid, event-replies")
	)
	simMode := takeFlag("simulate") // oculta: conjunto real sem rede (simulate.go)
	// oculta: teste de regressão de memória por DURAÇÃO (ex.: --simulate --stress=5m; ui/stress.go)
	stress := takeDuration("stress")
	flag.Parse()
	if *selfTest || *selfTestU {
		*langFlag = i18n.PT // o autoteste confere os textos em português
	}
	i18n.Set(*langFlag)
	if *helperUpd { // só vale como primeiro argumento
		return update.Auxiliar(version, nil, os.Stderr)
	}
	if *checkUpd || *selfUpd {
		return runUpdate(newUpdater(), *selfUpd)
	}

	// teto de memória do Go (o usuário pode sobrescrever com GOMEMLIMIT)
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(150 << 20)
	}

	// Renderizador por software (Cairo): ~55 MiB a menos que o GL/Vulkan nesta máquina.
	// Para voltar ao acelerado: GSK_RENDERER=gl (ou vulkan).
	if os.Getenv("GSK_RENDERER") == "" {
		os.Setenv("GSK_RENDERER", "cairo")
		if os.Getenv("GDK_DISABLE") == "" {
			os.Setenv("GDK_DISABLE", "gl,vulkan")
		}
	}

	nonUnique := *shot != "" || *selfTest || *selfTestU || *demoMode || simMode || stress > 0
	remote, err := ui.Register(nonUnique)
	if err != nil {
		fmt.Fprintln(os.Stderr, "aviso:", err)
	}
	if remote {
		return 0 // a instância que já estava aberta foi trazida para frente
	}

	o := ui.Options{
		Screenshot: *shot, ShotDelay: *shotDelay, OpenChat: *openChat, SelfTest: *selfTest, SelfTestUI: *selfTestU,
		NonUnique: nonUnique, ShotSearch: *search, ShotInfo: *info, ShotScrollUp: *scrollUp,
		ShotMenu: *menu, ShotArchived: *archived, ShotDialog: *dialog, Version: version, Bubble: *bubble,
		Stress: stress,
		// corretor: índices do pacote (ou build/spell, rodando da árvore do código) e o
		// dicionário pessoal junto dos dados do app
		SpellDirs:     append([]string{"/usr/share/whats-go/spell"}, media.DevDirs("build", "spell")...),
		SpellPersonal: filepath.Join(xdgDir("XDG_DATA_HOME", ".local/share"), "dicionario-pessoal.txt"),
	}
	if stress > 0 && !simMode && !*demoMode {
		fmt.Fprintln(os.Stderr, "--stress requer --simulate ou --demo")
		return 2
	}
	switch {
	case *dark:
		o.Theme = "dark"
	case *light:
		o.Theme = "light"
	}
	if w, h, ok := parseSize(*size); ok {
		o.Width, o.Height = w, h
	}

	if simMode {
		return runSimulate(o)
	}
	if *demoMode {
		tmp, err := os.MkdirTemp("", "whatsgo-demo-*")
		if err != nil {
			fmt.Fprintln(os.Stderr, "erro:", err)
			return 1
		}
		defer os.RemoveAll(tmp)
		st, err := store.Open(filepath.Join(tmp, "demo.db"))
		if err != nil {
			fmt.Fprintln(os.Stderr, "erro ao abrir o store:", err)
			return 1
		}
		defer st.Close()
		quiet := *shot != "" || *selfTest || *selfTestU
		be := demo.NewWithOptions(st, demo.Options{
			State: *demoState, MediaDir: filepath.Join(tmp, "media"), Live: !quiet, Quiet: quiet,
		})
		o.Store, o.Backend, o.Updater = st, be, be.Updater()
		o.Media = demo.NewMedia(filepath.Join(tmp, "gravacoes"))
		return ui.Run(o)
	}
	if *selfTest || *selfTestU {
		fmt.Fprintln(os.Stderr, "--selftest e --selftest-ui requerem --demo")
		return 2
	}

	rb, err := newRealBackend()
	if err != nil {
		fmt.Fprintln(os.Stderr, "erro:", err)
		return 1
	}
	defer rb.close()
	if v, _ := rb.st.Setting(model.SetAppLang); *langFlag == "" {
		i18n.Set(v)
	}
	o.Store, o.Backend, o.Media, o.Tools, o.OnActive = rb.st, rb.wa, rb, rb.tools, rb.wa.SetActive
	o.Updater = newUpdater()
	return ui.Run(o)
}

func parseSize(s string) (int, int, bool) {
	p := strings.SplitN(strings.ToLower(s), "x", 2)
	if len(p) != 2 {
		return 0, 0, false
	}
	w, err1 := strconv.Atoi(p[0])
	h, err2 := strconv.Atoi(p[1])
	return w, h, err1 == nil && err2 == nil && w > 0 && h > 0
}
