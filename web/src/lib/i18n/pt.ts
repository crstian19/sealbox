// European Portuguese (pt-PT): "ligação", "ficheiro", "palavra-passe",
// "eliminar", "transferir". None of the existing strings suggests Brazilian
// usage, which would read "link", "arquivo", "senha", "excluir", "baixar".
// Typed against en, so a missing key is a type error.

import type { en } from './en'

export const pt: Record<keyof typeof en, string> = {
	footer: 'Cifrado no seu navegador',
	language: 'Idioma',
	skipToContent: 'Pular para o conteúdo principal',
	headerNav: 'Site',
	leaveConfirm:
		'Sair desta página? O que ela contém não está guardado em mais lado nenhum e será perdido.',

	createTitle: 'Partilhar um segredo',
	createLead:
		'A ligação funciona o número de vezes que escolher e, depois, o segredo é eliminado. É cifrado antes de sair desta página.',
	secretLabel: 'Segredo',
	secretPlaceholder: 'Cole uma palavra-passe, uma chave, uma nota…',
	genKind: 'Tipo de valor',
	genKindPassword: 'Palavra-passe aleatória',
	genKindPassphrase: 'Frase-passe',
	genKindKey: 'Chave de API',
	genGenerate: 'Gerar',
	genLength: 'Comprimento',
	genSymbols: 'Símbolos',
	genWords: 'Palavras',
	genSeparator: 'Separador',
	genSepDash: 'Hífen',
	genSepSpace: 'Espaço',
	genSepDot: 'Ponto',
	genSepUnderscore: 'Sublinhado',
	genFormat: 'Formato',
	genFormatBase64: 'Base64url',
	genFormatHex: 'Hex',
	genRange: 'De {min} a {max}.',
	genLengthAdjusted: 'Comprimento ajustado para {n}.',
	genWordsAdjusted: 'Número de palavras ajustado para {n}.',
	genDone: 'Novo valor gerado.',
	genUndone: 'O texto anterior foi restaurado.',
	codeView: 'Vista de código',
	codeViewLabel: 'Segredo como código com números de linha',
	secretBoxLabel: 'Texto do segredo',
	answerBoxLabel: 'Texto da resposta',
	expiresLabel: 'Expira após',
	viewsLabel: 'Pode ser aberto',
	passwordLabel: 'Palavra-passe',
	passwordOptional: 'opcional',
	passwordMandatory: 'obrigatória',
	passwordShow: 'Mostrar palavra-passe',
	passwordHide: 'Ocultar palavra-passe',
	strengthWeak: 'Fraca',
	strengthFair: 'Razoável',
	strengthGood: 'Boa',
	strengthStrong: 'Forte',
	passwordRequired:
		'Introduza uma palavra-passe para criar a ligação ou desligue o interruptor da palavra-passe.',
	passwordHint:
		'Precisa dela para criar a ligação e quem a receber também vai precisar. Envie-a por outro meio.',
	createButton: 'Criar ligação',
	shortcut: 'ou prima {keys}',
	creating: 'A cifrar…',
	tooLong: 'Este segredo é demasiado longo. Remova cerca de {n} caracteres.',
	createFailed:
		'Não foi possível criar o segredo. Tente novamente daqui a pouco.',
	createCancelled: 'Envio cancelado. Nada foi partilhado.',
	backendDown:
		'O serviço não conseguiu responder agora. Tente novamente daqui a pouco.',
	networkDown:
		'O servidor não responde. Verifique a ligação à Internet e tente novamente.',
	readLost:
		'A ligação caiu antes de a resposta chegar. Esta tentativa pode ter gasto uma abertura. Verifique a ligação à Internet e tente novamente.',
	createRestricted:
		'Nesta instância, só é possível criar segredos a partir da rede da empresa.',
	tooMany: 'Demasiados pedidos. Tente novamente em {s} segundos.',
	tooManyMinute:
		'Demasiados pedidos. Tente novamente daqui a cerca de 1 minuto.',
	tooManyMinutes:
		'Demasiados pedidos. Tente novamente daqui a cerca de {n} minutos.',
	attachLabel: 'Anexar ficheiros',
	attachButton: 'Adicionar ficheiros',
	attachDrop: 'Largue os ficheiros aqui',
	attachHint: 'Até {count} ficheiros, {maxSize} cada. Total {maxTotal}.',
	attachRemove: 'Remover {name}',
	attachCountZero: 'Nenhum ficheiro anexado.',
	attachCountOne: '1 ficheiro anexado.',
	attachCountMany: '{n} ficheiros anexados.',
	fileTooBig: '{name} é demasiado grande. O limite é {size}.',
	fileTooMany: 'Demasiados ficheiros. O limite é {count}.',
	totalTooBig: 'O tamanho total ultrapassa o limite. Remova alguns ficheiros.',
	fileDone: '{name}: {done} de {total}',
	uploadProgress: 'Progresso do envio',
	uploadingFile: 'A carregar {name}…',
	finishing: 'A terminar…',
	filesRevealed: 'Os seus ficheiros',
	download: 'Transferir',
	downloadFile: 'Transferir {name}',
	downloading: 'A transferir…',
	downloadDone: 'Transferido',

	hour: '1 hora',
	hours: '{n} horas',
	day: '1 dia',
	days: '{n} dias',
	week: '1 semana',
	once: '1 vez',
	times: '{n} vezes',

	readyTitle: 'A sua ligação está pronta',
	readyLead:
		'Qualquer pessoa com esta ligação pode abrir o segredo {views}. Expira em {when}.',
	readyLeadPassword:
		'Quem tiver esta ligação e a palavra-passe pode abrir o segredo {views}. Expira em {when}.',
	readyPasswordHint:
		'Envie a palavra-passe por outro meio; aqui já não é mostrada.',
	readyOnce: 'uma vez',
	readyTimes: '{n} vezes',
	copy: 'Copiar',
	copied: 'Copiado',
	copyFailed: 'Prima {key}+C para copiar',
	copyFailedTouch: 'Copie o texto selecionado',
	copyLink: 'Ligação para enviar',
	splitTitle: 'Envie a ligação e a chave em separado',
	splitLead:
		'Mais seguro: envie cada uma por um meio diferente, por exemplo a ligação por e-mail e a chave por chat.',
	linkNoKey: 'Ligação sem chave',
	keyOnly: 'Chave',
	manageTitle: 'Ligação de gestão',
	manageLead:
		'Guarde esta ligação privada para ver se o segredo foi lido ou para o eliminar. Só é mostrada uma vez.',
	newSecret: 'Partilhar outro segredo',
	// Entregar a ligação: o QR para um telemóvel, o mailto para uma caixa de correio.
	showQr: 'Ver QR',
	qrAlt: 'Código QR da ligação',
	qrHint:
		'O código leva a ligação inteira, com a chave: aponte a câmara de um telemóvel e o segredo abre-se aí.',
	shareByEmail: 'Enviar por e-mail',
	emailSubject: 'Um segredo para si',
	emailIntro: 'Partilhei um segredo consigo. Abra esta ligação para o ler:',
	emailNote: 'A ligação funciona o número de vezes que escolhi.',
	emailPasswordNote: 'Vai pedir uma palavra-passe, que lhe envio em separado.',
	emailHint:
		'O seu fornecedor de e-mail verá esta ligação. Para um segredo sensível, envie a ligação e a chave em separado.',
	rememberLabel: 'Memorizar neste dispositivo',
	rememberHint:
		'Acrescenta a ligação de gestão a este navegador. A ligação em si e a chave nunca são guardadas.',

	// Ligações recentes neste dispositivo (opcional, só ligações de gestão).
	recentLink: 'Recentes',
	recentTitle: 'Ligações recentes neste dispositivo',
	recentLead:
		'As ligações de gestão guardadas neste navegador, com o estado atual.',
	recentNote:
		'Qualquer pessoa que use este navegador vê estas ligações e pode abrir a respetiva página de gestão: mostra se um segredo foi lido e permite eliminá-lo. Nunca abre o segredo.',
	recentEmpty: 'Ainda não há ligações guardadas neste dispositivo.',
	recentManage: 'Gerir',
	recentManageRow: 'Gerir ligação {n}, criada em {date}',
	recentRemove: 'Remover',
	recentRemoveRow: 'Remover ligação {n}, criada em {date}',
	recentClearAll: 'Esvaziar a lista',
	undo: 'Desfazer',
	recentRemoved: 'A ligação foi removida.',
	recentCleared: 'A lista foi esvaziada.',
	recentRestored: 'A lista foi restaurada.',
	recentStatusFailed: 'Estado indisponível',

	revealTitle: 'Alguém partilhou um segredo consigo',
	revealLead:
		'Alguém lhe enviou um segredo através de {name}. Pode ser aberto {views}; cada abertura gasta uma visualização, por isso abra-o quando estiver pronto para o guardar.',
	revealOnceLeft: 'uma única vez',
	revealTimesLeft: 'mais {n} vezes',
	filesNoticeOne: 'Inclui 1 ficheiro, cerca de {size} no total.',
	filesNotice: 'Inclui {n} ficheiros, cerca de {size} no total.',
	filesDownloadBefore:
		'Os ficheiros podem ser transferidos durante 10 minutos após revelar o segredo, ou até expirar em {when}.',
	answerFilesDownloadBefore:
		'Se a resposta incluir ficheiros, podem ser transferidos durante 10 minutos após a abrir.',
	filesDownloadUntil:
		'Os ficheiros podem ser transferidos até {when} (10 minutos após revelar).',
	filesDownloadSoon:
		'Os ficheiros podem ser transferidos durante mais 1 minuto.',
	filesDownloadEnding:
		'Os ficheiros podem ser transferidos durante menos de um minuto.',
	filesDownloadOver:
		'O tempo de transferência terminou. Os ficheiros só podem ser transferidos nos 10 minutos seguintes à revelação do segredo.',
	answerFilesDownloadOver:
		'O tempo de transferência terminou. Os ficheiros só podem ser transferidos nos 10 minutos seguintes à abertura da resposta.',
	revealButton: 'Revelar segredo',
	tooLargeNoFSA:
		'Estes ficheiros são demasiado grandes para este navegador. Use o Chrome, o Edge ou outro navegador Chromium no computador ou no Android.',
	revealing: 'A decifrar…',
	passwordNeeded: 'Este segredo está protegido com uma palavra-passe.',
	passwordWrong:
		'Essa palavra-passe não funcionou. Verifique-a e tente novamente.',
	keyNeeded:
		'Introduza a chave que recebeu em separado. Se lhe enviaram uma única ligação completa, abra-a de novo a partir da sua mensagem.',
	reopenTitle: 'Abra a ligação de novo',
	reopenLead:
		'Esta página já não tem a chave que vinha com a ligação. Abra de novo a ligação original a partir da sua mensagem.',
	reopenPrivateLead:
		'Esta página já não tem a chave que vinha com a ligação. Abra-a de novo a partir do local onde a guardou.',
	keyLabel: 'Chave',
	keyPlaceholder: '43 caracteres',
	keyContinue: 'Continuar',
	keyInvalid: 'Isso não parece uma chave do sealbox. Tem 43 caracteres.',
	keyOtherSecret:
		'Essa ligação é de outro segredo. Cole apenas a chave desta ligação ou abra a outra ligação.',
	secretRevealed: 'Aqui está o seu segredo',
	revealedGone:
		'Foi a última visualização: o segredo foi eliminado do servidor.',
	revealedLeftOne: 'Pode ser aberto mais uma vez até expirar.',
	revealedLeft: 'Pode ser aberto mais {n} vezes até expirar.',
	copySecret: 'Copiar segredo',
	goneTitle: 'Este segredo não está disponível',
	goneLead:
		'Pode já ter sido aberto, ter expirado ou ter sido eliminado, ou a ligação pode estar incompleta. Peça uma nova a quem o enviou.',
	checking: 'A verificar a ligação…',
	notFoundTitle: 'Página não encontrada',
	notFoundLead:
		'Não há nenhuma página neste endereço. Verifique a ligação ou volte ao início.',
	homeLink: 'Ir para a página inicial',

	signInTitle: 'Inicie sessão para criar um segredo',
	signInLead:
		'Inicie sessão com a sua conta da empresa para criar um segredo. Abrir um segredo nunca requer conta.',
	signInButton: 'Iniciar sessão',
	signInGitHub: 'Iniciar sessão com o GitHub',
	signOut: 'Terminar sessão',
	sessionExpired:
		'A sua sessão expirou. Inicie sessão novamente para criar o segredo.',
	manageHeading: 'Estado do segredo',
	stateReady: 'Ainda não aberto',
	stateRead: 'Aberto',
	stateReadGone: 'Aberto · eliminado do servidor',
	stateOpenedView: 'Aberto · resta 1 abertura',
	stateOpenedViews: 'Aberto · restam {n} aberturas',
	charsLeft: 'Faltam cerca de {n} caracteres',
	statePending: 'A ser criado',
	stateBurned: 'Eliminado',
	stateExpired: 'Expirado',
	viewsLeft: 'Visualizações restantes',
	created: 'Criado',
	expires: 'Expira',
	firstOpened: 'Aberto pela primeira vez',
	deletedAt: 'Eliminado',
	never: 'Ainda não',
	deleteNow: 'Eliminar o segredo agora',
	deleteConfirm: 'Eliminar? A ligação deixa de funcionar para todos.',
	deleteFailed:
		'Não foi possível eliminar o segredo. Tente novamente daqui a pouco.',
	deleteUnknown:
		'O servidor não respondeu, por isso o segredo pode já estar eliminado. Tente novamente para ter a certeza.',
	cancel: 'Cancelar',
	holdToDelete: 'Mantenha premido para eliminar',
	holdHint: 'Mantenha Espaço ou Enter premido, ou prima duas vezes.',
	pressAgainToDelete: 'Prima outra vez para eliminar',
	deleting: 'A eliminar…',
	deleted: 'O segredo foi eliminado.',
	titleDeleted: 'Segredo eliminado',
	deletedLead:
		'O segredo já não está no servidor, por isso nenhuma das ligações funciona. Pode partilhar outro segredo.',
	manageGone: 'Esta ligação de gestão já não é válida ou está incompleta.',
	refresh: 'Atualizar',
	refreshSaved: 'Atualizado',
	refreshFailed: 'Não foi possível atualizar',

	requestInstead: 'Pedir um segredo',
	shareInstead: 'Partilhar um segredo',
	requestTitle: 'Pedir um segredo',
	requestLead:
		'Recebe uma ligação para enviar a quem tem o segredo. A resposta chega uma vez e só se abre com uma ligação privada que guarda.',
	createRequestButton: 'Criar pedido',
	requestTtlTitle: 'Durante quanto tempo o pedido fica aberto?',
	requestTtlLead: 'Depois deste tempo, já ninguém pode responder.',
	requestTtlButton: 'Criar as ligações',
	requestFailed:
		'Não foi possível criar o pedido. Tente novamente daqui a pouco.',
	limitsFailed:
		'Não foi possível carregar os limites. Verifique a ligação e tente novamente.',
	requestReadyTitle: 'As suas ligações de pedido estão prontas',
	requestReadyLead:
		'Duas ligações: a pública para enviar, a privada para guardar.',
	copyPublicLink: 'Ligação pública',
	publicLinkLead:
		'Envie esta ligação a quem tem o segredo. Qualquer pessoa com ela pode responder-lhe uma vez.',
	copyPrivateLink: 'Ligação privada',
	privateLinkLead:
		'Esta ligação é a única forma de abrir a resposta mais tarde e não é guardada em lado nenhum. Guarde-a em local seguro.',
	respondTitle: 'Alguém lhe pediu um segredo',
	respondLead:
		'Alguém lhe pediu um segredo através de {name}. O que enviar, texto ou ficheiros, é cifrado neste navegador, e só essa pessoa o pode abrir.',
	respondButton: 'Enviar resposta',
	respondFailed:
		'Não foi possível enviar a resposta. Tente novamente daqui a pouco.',
	respondGoneTitle: 'Este pedido não está disponível',
	respondGoneLead:
		'Pode já ter sido respondido, ter expirado, ou a ligação pode estar incompleta. Peça uma nova a quem a enviou.',
	respondLocked:
		'O envio já começou, por isso a resposta já não pode mudar. Tente novamente para o terminar.',
	respondMaybeSent:
		'A sua resposta pode já ter chegado. Pergunte a quem a pediu antes de a enviar outra vez.',
	respondHeld:
		'Uma tentativa anterior ainda retém este pedido. Espere 2 minutos e tente novamente.',
	keyMismatchTitle: 'Esta ligação não corresponde ao pedido',
	keyMismatchLead:
		'Algo alterou a ligação no caminho. Não foi enviado nada. Não a use: peça uma ligação nova.',
	sentTitle: 'Enviado',
	sentLead:
		'Só quem pediu o consegue ler. É eliminado depois de o abrir uma vez.',
	actionFailed: 'Falhou',
	tryAgain: 'Repetir',
	openTitle: 'Abrir a resposta ao seu pedido',
	openLead:
		'Se alguém já respondeu, pode abri-la uma vez; é eliminada logo depois.',
	openButton: 'Abrir a resposta',
	openGoneTitle: 'Esta resposta não está disponível',
	openGoneLead:
		'Pode ainda não ter sido respondido. Também pode já ter sido aberta ou o pedido pode ter expirado. Pode abrir esta mesma ligação privada mais tarde para verificar.',
	checkAgain: 'Verificar novamente',
	brokenTitle: 'Esta ligação privada não é válida',
	brokenLead:
		'A resposta só se abre com ela. Abra exatamente a ligação privada que guardou quando criou o pedido.',
	answerTitle: 'Aqui está a sua resposta',
	answerGone: 'Foi a única visualização: a resposta foi eliminada do servidor.',
	copyAnswer: 'Copiar resposta',
	introWhoTitle: 'Quem vê o quê',
	introSample: 'Olá, mundo',
	introYou: 'Quem envia',
	introYouText: 'Cola o segredo. É cifrado neste navegador antes de sair.',
	introServer: 'O servidor',
	introServerText:
		'Guarda o texto cifrado, o tamanho aproximado, as datas e o seu endereço IP para limitar abusos. Nunca a chave, a palavra-passe nem os nomes dos ficheiros.',
	introReader: 'Quem recebe',
	introReaderText:
		'Abre a ligação, que leva a chave. Depois é eliminado, ou antes se expirar.',
	introAgentTitle: 'Ou deixe que o seu agente o faça',
	introAgentText:
		'Ligue o sealbox por MCP e o seu agente pode enviar um segredo, pedir um a alguém e usar a resposta sem a ler.',
	introAgentCopy: 'Copiar a configuração',
	introAgentLink: 'Como ligá-lo',
	introAgentExample: 'Exemplo de um agente que pede uma palavra-passe',
	introAgentAsk: '«Pede à Ana a palavra-passe da base de dados e guarda-a.»',
	introAgentStep1: 'Cria uma ligação para a Ana',
	introAgentStep2: 'Guarda a resposta num ficheiro',
	introAgentSees: 'O que o seu agente vê',
	introAgentNav: 'Usar a partir do seu agente',
	introQ1: 'E se alguém abrir a ligação antes da pessoa certa?',
	introA1:
		'Quem abre primeiro gasta uma visualização e, numa ligação de uso único, o segredo é eliminado logo que é revelado. Envie a ligação e a chave por canais diferentes para que só o destinatário a possa abrir.',
	introQ2: 'Posso recuperá-lo?',
	introA2:
		'Não: o servidor só guarda conteúdo cifrado e nunca tem a chave, por isso um segredo aberto, expirado ou eliminado não pode ser recuperado. Crie uma ligação nova e envie-a outra vez.',
	introQ3: 'Para que serve a palavra-passe?',
	introA3:
		'É combinada com a chave no seu navegador, por isso a ligação sozinha não abre o segredo. Envie-a por outro meio; uma tentativa falhada conta apenas como tentativa falhada e não elimina o segredo.',
	introQ4: 'Posso instalá-lo no meu servidor?',
	introA4Lead: 'Sim, é código aberto e é executado num contentor.',
	introA4Link: 'A instalação e a configuração estão no README.',

	theme: 'Tema',
	themePresets: 'Cor',
	themeTerminal: 'Terminal',
	themeLacre: 'Lacre',
	themeCiruela: 'Ciruela',
	themeBrand: 'Cor da marca',
	themeBlue: 'Azul',
	themeTeal: 'Turquesa',
	themeAmber: 'Âmbar',
	themeViolet: 'Violeta',
	themeCustom: 'Cor personalizada',
	themeAppearance: 'Aspeto',
	themeStyle: 'Estilo',
	themeNeutral: 'Neutro',
	themeMaterial: 'Material',
	themeLight: 'Claro',
	themeDark: 'Escuro',
	themeSystem: 'Sistema',
}
