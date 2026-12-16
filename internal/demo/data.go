package demo

// Dados fictícios em pt-BR para o modo demonstração.

type person struct {
	jid, name, phone string
	photo            bool
}

const selfJID = "5511999990000@s.whatsapp.net"

func pj(num string) string { return num + "@s.whatsapp.net" }

var people = []person{
	{pj("5511987650001"), "Mãe", "+55 11 98765-0001", true},
	{pj("5511987650002"), "Carla Mendes", "+55 11 98765-0002", true},
	{pj("5511987650003"), "João Pedro", "+55 11 98765-0003", false},
	{pj("5521987650004"), "Rafael Oliveira", "+55 21 98765-0004", true},
	{pj("5511987650005"), "Beatriz Santos", "+55 11 98765-0005", false},
	{pj("5531987650006"), "Lucas Ferreira", "+55 31 98765-0006", false},
	{pj("5511987650007"), "Ana Clara", "+55 11 98765-0007", true},
	{pj("5541987650008"), "Pedro Henrique", "+55 41 98765-0008", false},
	{pj("5511987650009"), "Juliana Costa", "+55 11 98765-0009", true},
	{pj("5511987650010"), "Marcos Vinícius", "+55 11 98765-0010", false},
	{pj("5551987650011"), "Fernanda Lima", "+55 51 98765-0011", false},
	{pj("5511987650012"), "Thiago Rocha", "+55 11 98765-0012", true},
	{pj("5511987650013"), "Pai", "+55 11 98765-0013", false},
	{pj("5511987650014"), "Vó Lurdes", "+55 11 98765-0014", true},
	{pj("5511987650015"), "Dr. Ricardo Alves (dentista)", "+55 11 98765-0015", false},
	{pj("5511987650016"), "Gabriel Souza", "+55 11 98765-0016", false},
	{pj("5511987650017"), "Camila Ribeiro", "+55 11 98765-0017", false},
	{pj("5511987650018"), "Bruno Martins", "+55 11 98765-0018", false},
	{pj("5511987650019"), "Larissa Almeida", "+55 11 98765-0019", true},
	{pj("5511987650020"), "Felipe Barbosa", "+55 11 98765-0020", false},
	{pj("5511987650021"), "Mariana Duarte", "+55 11 98765-0021", false},
	{pj("5511987650022"), "Oficina do Zé", "+55 11 98765-0022", false},
	{pj("5511987650023"), "Leonardo Pires", "+55 11 98765-0023", false},
	{pj("5511987650024"), "Patrícia Gomes", "+55 11 98765-0024", false},
}

type group struct {
	jid, name, topic string
	members          []int // índices em people
}

var groups = []group{
	{"120363000000000001@g.us", "Família Andrade ❤️", "Grupo da família. Sem correntes, por favor 🙏", []int{0, 12, 13, 1, 2, 6}},
	{"120363000000000002@g.us", "Equipe Dev 🚀", "Deploy só de terça a quinta", []int{3, 4, 5, 7, 9, 11, 15, 16, 17}},
	{"120363000000000003@g.us", "Condomínio Primavera", "Avisos do condomínio", []int{18, 19, 20, 22, 23}},
	{"120363000000000004@g.us", "Futebol de quinta ⚽", "", []int{2, 3, 5, 9, 11, 15, 17, 19}},
	{"120363000000000005@g.us", "Viagem Chapada 2027", "Planejamento da viagem de janeiro", []int{1, 6, 8, 10}},
	{"120363000000000006@g.us", "Turma Facul 2015", "", []int{4, 7, 8, 10, 16, 20}},
}

// Frases para o gerador de conversa longa.
var phrases = []string{
	"Bom dia! ☀️", "Bom dia, gente", "Alguém viu meu carregador?", "Hahaha não acredito 😂",
	"Chego em 10 minutos", "Tô saindo agora", "Beleza, combinado", "Pode deixar",
	"Que horas é o almoço no domingo?", "Vou levar a sobremesa 🍰", "Alguém precisa de carona?",
	"Obrigado!!", "Valeu 👍", "Kkkkkkk", "Sério??", "Nossa, que demais", "Saudades de vocês ❤️",
	"Vocês viram o jogo ontem?", "Que frio hoje 🥶", "Tá chovendo muito aqui", "Já chegaram?",
	"Feliz aniversário!!! 🎉🎂", "Parabéns!! Muitas felicidades", "Depois me manda a receita",
	"Comprei pão, alguém quer?", "O mercado tava lotado", "Esqueci a chave de novo 🤦",
	"Tô no trânsito", "Daqui a pouco eu ligo", "Pode ser às 19h?", "Fechado",
	"Vou ver e te falo", "Amanhã eu passo aí", "Boa noite, gente 🌙", "Durmam bem",
	"Alguém lembra o nome daquele restaurante na praia?", "Era *Maré Alta*, acho",
	"Mandei no seu e-mail", "Não chegou ainda", "Olha o spam", "Achei! Obrigada",
	"Gente, o vô tá perguntando do almoço", "Tudo certo por aqui", "E aí, como foi a consulta?",
	"Foi tranquilo, só preciso voltar mês que vem", "Que bom!", "Ufa 😅",
	"Vou fazer churrasco sábado, quem topa?", "Eu topo!", "Conta comigo", "Levo a cerveja 🍺",
	"Não vou conseguir, tenho plantão", "Que pena!", "Fica pra próxima", "Com certeza",
	"Alguém tem o telefone do encanador?", "Te passo já", "Mãe, liga pra mim quando puder",
	"O cachorro comeu meu chinelo 🐶", "Hahahaha clássico", "Tá vendo o que dá deixar no chão",
	"Já pagou a conta de luz?", "Paguei ontem", "Perfeito",
}

var longTexts = []string{
	"Gente, só pra avisar: o almoço de domingo vai ser na casa da vó às 13h. Cada um leva um prato, " +
		"eu vou fazer a lasanha e o Pedro disse que leva o refrigerante. Quem puder chegar mais cedo pra " +
		"ajudar a arrumar a mesa, agradeço muito! Ah, e não esqueçam que é aniversário do tio Beto, então " +
		"se alguém quiser fazer uma vaquinha pro presente é só me chamar no privado. Beijos 😘",
	"Pessoal, recebi o boleto do IPTU e esse ano veio com aumento de quase 12%. Vou tentar ver na " +
		"prefeitura se dá pra parcelar em 10 vezes sem juros como no ano passado. Se alguém souber de " +
		"algum desconto pra pagamento à vista me avisa, tá? Senão a gente divide como sempre.",
	"Resumo da reunião de hoje:\n1. A reforma da cozinha começa dia 15\n2. O orçamento ficou em R$ 18.400\n" +
		"3. Vamos precisar ficar uns dias sem fogão\n4. O pintor vem na semana seguinte\n\nQualquer dúvida me liga!",
}

var replies = []string{
	"Opa, recebi!", "Show 👏", "Kkkkk boa", "Entendi", "Pode ser", "👍", "Daqui a pouco te respondo",
	"Tô em reunião, já falo contigo", "Perfeito, obrigado!", "Ahh que legal", "Combinado então",
	"Haha verdade", "Vou ver aqui", "Sim sim", "Ok!",
}

var emojis = []string{"❤️", "😂", "👍", "😮", "😢", "🙏", "🔥", "🎉"}

var transcripts = []string{
	"Oi, tudo bem? Então, eu tô passando no mercado agora, queria saber se precisa de alguma coisa " +
		"pra casa. Me fala aí que eu já levo. Beijo.",
	"Fala, cara! Cheguei aqui no escritório, o pessoal já tá esperando a gente pra reunião. Vem logo.",
	"Mãe, tô chegando, só vou passar na farmácia antes. Uns vinte minutinhos.",
}
