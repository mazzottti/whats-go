package i18n

// Envio de vários arquivos e de visualização única (internal/ui/attach.go, internal/wa/send.go).
func init() {
	register(func() map[string]string {
		return map[string]string{
			"Enviar arquivos":    "Send files",
			"%d arquivos":        "%d files",
			"Visualização única": "View once",
			"enviar os arquivos": "send the files",
			"Dá para enviar até %d arquivos de uma vez: só os %d primeiros foram incluídos": "You can send up to %d files at once: only the first %d were included",
			"visualização única só vale para foto ou vídeo":                                 "view once only works for photos and videos",
		}
	})
}
