package i18n

// Visualização única (internal/ui/viewonce.go, internal/wa).
func init() {
	register(func() map[string]string {
		return map[string]string{
			"Aberta":          "Opened",
			"Ouça no celular": "Listen on your phone",
			"Rever mensagens de visualização única": "Replay view once messages",
			"Fotos e vídeos de visualização única que você receber podem ser abertos mais de uma vez neste computador. Quem enviou continua vendo a mensagem como de visualização única.": "View once photos and videos you receive can be opened more than once on this computer. The sender still sees the message as view once.",
			"esta mensagem de visualização única já foi aberta": "this view once message has already been opened",
			"marcar a mensagem como aberta":                     "mark the message as opened",
		}
	})
}
