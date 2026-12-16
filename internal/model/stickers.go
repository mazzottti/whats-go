package model

import (
	"context"
	"errors"
)

// Figurinhas do seletor do compositor (favoritas, recentes, recebidas e mais usadas).

// Sticker é uma figurinha mostrada no seletor.
type Sticker struct {
	// Key identifica a figurinha (SHA-256 do arquivo em base64, quando conhecido); deduplica
	// e é a chave das favoritas.
	Key string
	// Mensagem de origem (favoritada a partir de uma mensagem, ou recente). Vazio para
	// figurinhas que vieram só do celular.
	ChatJID, MsgID string
	Path           string // arquivo local (webp); "" ou inexistente = ainda não baixado
	Thumb          []byte // miniatura embutida (pode ser nil)
	Mime           string
	Width, Height  int
	Animated       bool
	Lottie         bool  // figurinha Lottie (arquivo .was; a interface converte para WebP animado)
	TS             int64 // unix: quando foi favoritada / enviada ou recebida
	Meta           []byte
	// Phone: veio do celular (favorita do app state ou recente do histórico); false = só
	// deste computador.
	Phone bool
	// Uses: peso de uso (FrequentStickers: envios meus neste computador + peso do celular).
	Uses float64
}

// StickerRef é o mínimo de uma mensagem de figurinha para montar as listas do seletor
// (sem miniatura nem texto): a varredura do banco fica leve.
type StickerRef struct {
	ChatJID, ID string
	TS          int64
	Meta        []byte
	Path        string
}

// Stickers é implementado pelos backends que oferecem o seletor de figurinhas. Opcional:
// a UI testa `backend.(model.Stickers)`. As listas são locais e rápidas, não repetem a
// mesma figurinha e aceitam limit <= 0 (= 500).
type Stickers interface {
	// FavoriteStickers devolve as favoritas, mais recentes primeiro.
	FavoriteStickers(limit int) ([]Sticker, error)
	// RecentStickers devolve as figurinhas que eu enviei (deste computador ou do celular,
	// incluindo as recentes informadas pelo celular), mais recentes primeiro.
	RecentStickers(limit int) ([]Sticker, error)
	// ReceivedStickers devolve as figurinhas recebidas nas conversas, mais recentes primeiro.
	ReceivedStickers(limit int) ([]Sticker, error)
	// FrequentStickers devolve as mais usadas (meus envios + peso do celular, em Uses), da
	// mais usada para a menos.
	FrequentStickers(limit int) ([]Sticker, error)
	// IsFavoriteSticker diz se a figurinha da mensagem está nas favoritas. Rápido (local).
	IsFavoriteSticker(chatJID, msgID string) bool
	// SetFavoriteSticker adiciona/remove a figurinha da mensagem das favoritas e emite
	// EvStickers. Só local (não avisa o celular).
	SetFavoriteSticker(chatJID, msgID string, fav bool) error
	// RemoveFavoriteSticker tira uma favorita pela chave (seletor) e emite EvStickers. Só local.
	RemoveFavoriteSticker(key string) error
	// StickerFile garante o arquivo local da figurinha (baixa se preciso) e devolve o caminho.
	// Não espera o celular: ErrStickerRenewing = o link venceu e o reenvio foi pedido (o
	// resultado chega por EvStickerFiles); ErrStickerExpired = o reenvio já falhou.
	StickerFile(ctx context.Context, s Sticker) (string, error)
	// RetryStickers pede de novo ao celular as figurinhas que falharam (ação manual). Não
	// bloqueia; o resultado chega por EvStickerFiles.
	RetryStickers(keys []string)
	// StickerSound garante o arquivo do som de uma figurinha com áudio (mensagem com
	// Extra "sound":true), baixando se preciso, e devolve o caminho.
	StickerSound(ctx context.Context, chatJID, msgID string) (string, error)
}

// ErrStickerRenewing: o link de download venceu e o reenvio foi pedido ao celular; a
// figurinha chega depois por EvStickerFiles.
var ErrStickerRenewing = errors.New("O link desta figurinha venceu. Pedimos ao celular para enviá-la de novo.")

// ErrStickerExpired: o link de download venceu e o celular não a reenviou (ou não respondeu).
var ErrStickerExpired = errors.New("O link desta figurinha venceu e o celular não a enviou de novo. Confira se ele está ligado e com internet e tente de novo.")

// EvStickers: as listas de figurinhas mudaram (favoritas locais ou vindas do celular).
type EvStickers struct{}

// EvStickerFiles: resultado dos reenvios pedidos ao celular. Ready: chave → caminho do
// arquivo já baixado; Failed: chaves que não vieram (StickerFile passa a devolver
// ErrStickerExpired para elas).
type EvStickerFiles struct {
	Ready  map[string]string
	Failed []string
}

func (EvStickers) isEvent()     {}
func (EvStickerFiles) isEvent() {}
