package i18n

// Atualização pelo próprio app e modelo de transcrição (internal/ui/update.go).
func init() {
	register(func() map[string]string {
		return map[string]string{
			"Whats-Go %s disponível":       "Whats-Go %s is available",
			"Atualizar":                    "Update",
			"Ver novidades":                "What's new",
			"Dispensar":                    "Dismiss",
			"Agora não":                    "Not now",
			"Não avisar desta versão":      "Skip this version",
			"Atualizando para a versão %s": "Updating to version %s",
			"Baixando: %s de %s":           "Downloading: %s of %s",
			"Baixando: %s":                 "Downloading: %s",
			"Instalando: o sistema vai pedir a sua senha.": "Installing: the system will ask for your password.",
			"Não foi possível atualizar":                   "Couldn't update",
			"Whats-Go %s instalado":                        "Whats-Go %s installed",
			"Reiniciar":                                    "Restart",
			"Há mensagem não enviada. Reinicie quando puder para usar a versão nova.": "You have an unsent message. Restart when you can to use the new version.",
			"Versão %s disponível":                   "Version %s is available",
			"Download de %s":                         "%s download",
			"Atualizações":                           "Updates",
			"Procurar atualizações":                  "Check for updates",
			"Procurando atualizações…":               "Checking for updates…",
			"Não foi possível procurar atualizações": "Couldn't check for updates",
			"Você está na versão mais recente":       "You're on the latest version",
			"Última consulta: %s":                    "Last checked: %s",
			"Procurar atualizações automaticamente":  "Check for updates automatically",
			"Consulta o GitHub ao abrir e a cada 5 horas, sem enviar seus dados.": "Checks GitHub on startup and every 5 hours, without sending your data.",
			"Baixar": "Download",
			"Baixar modelo de transcrição (≈ 500 MB)":                                                      "Download transcription model (≈ 500 MB)",
			"Modelo de transcrição":                                                                        "Transcription model",
			"Sem ele, os áudios não podem ser transcritos neste computador.":                               "Without it, audio can't be transcribed on this computer.",
			"Não foi possível instalar o modelo de transcrição":                                            "Couldn't install the transcription model",
			"Modelo instalado: a transcrição já funciona":                                                  "Model installed: transcription now works",
			"Baixar o modelo de transcrição?":                                                              "Download the transcription model?",
			"Para transcrever áudios neste computador é preciso baixar o modelo (≈ 500 MB) uma única vez.": "To transcribe audio on this computer, you need to download the model (≈ 500 MB) once.",
			"o modelo de transcrição não está instalado":                                                   "the transcription model is not installed",
			"instalação cancelada":                                                                         "installation canceled",
		}
	})
}
