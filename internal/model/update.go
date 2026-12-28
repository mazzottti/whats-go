package model

import (
	"context"
	"errors"
)

// Atualização do aplicativo: contrato entre a interface e internal/update.

// Configurações.
const (
	SetUpdateCheck = "update_check" // "1" (padrão): procura versão nova uma vez por dia; "0": só quando pedido
	SetUpdateLast  = "update_last"  // Unix da última consulta automática
	SetUpdateSkip  = "update_skip"  // versão que a pessoa mandou não avisar mais
	SetUpdateFound = "update_found" // versão achada na última consulta (JSON, só da interface)
)

// Update descreve uma versão publicada mais nova que a instalada.
type Update struct {
	Version string // "1.3.0", sem o "v"
	Page    string // página da versão, para "ver novidades"
	Size    int64  // bytes a baixar para instalar neste sistema; 0 = desconhecido
}

// Updater consulta e instala versões novas. Nenhum método pode ser chamado na thread da
// interface: todos fazem rede ou esperam o instalador do sistema.
type Updater interface {
	// Check consulta a última versão publicada. nil, nil = a instalada já é a última.
	Check(ctx context.Context) (*Update, error)
	// CanInstall diz se este sistema permite instalar pelo app (programa instalado por pacote
	// .deb ou .rpm e com como pedir a senha de administrador). Se não, a interface só avisa
	// e abre a página da versão.
	CanInstall() bool
	// Install baixa o pacote de u, confere a assinatura e a soma e instala (o sistema pede a
	// senha). progress pode ser nil; total 0 = tamanho desconhecido. Sem erro, o programa em
	// disco já é o novo e o app deve reiniciar. ErrUpdateCanceled = a pessoa negou a senha.
	Install(ctx context.Context, u *Update, progress func(done, total int64)) error
	// ModelInstalled diz se o modelo de transcrição (pacote separado) está instalado.
	ModelInstalled() bool
	// InstallModel baixa e instala o pacote do modelo de transcrição da última versão publicada.
	InstallModel(ctx context.Context, progress func(done, total int64)) error
}

// ErrUpdateCanceled: a pessoa fechou ou negou o pedido de senha do instalador.
var ErrUpdateCanceled = errors.New("instalação cancelada")
