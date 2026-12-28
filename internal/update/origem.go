//go:build !updatetest

package update

const origemDeProducao = true

// origemPadrao é a única origem das atualizações: não há opção nem variável que a troque.
func origemPadrao() origem {
	return origem{
		api: "https://api.github.com",
		web: "https://github.com",
		permitidas: []string{ // o download redireciona para um destes dois últimos
			"https://api.github.com", "https://github.com",
			"https://release-assets.githubusercontent.com", "https://objects.githubusercontent.com",
		},
		chaves: ChavesPublicas(),
	}
}
