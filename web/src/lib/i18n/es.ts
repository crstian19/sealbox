// Spanish (Spain). Typed against en, so a missing key is a type error.

import type { en } from './en'

export const es: Record<keyof typeof en, string> = {
	footer: 'Cifrado en tu navegador',
	language: 'Idioma',
	skipToContent: 'Saltar al contenido principal',
	headerNav: 'Sitio',
	leaveConfirm:
		'¿Salir de esta página? Lo que contiene no está guardado en ningún otro sitio y se perderá.',

	createTitle: 'Comparte un secreto',
	createLead:
		'El enlace sirve las veces que elijas y después el secreto se borra. Se cifra antes de salir de esta página.',
	secretLabel: 'Secreto',
	secretPlaceholder: 'Pega una contraseña, una clave, una nota…',
	genKind: 'Tipo de valor',
	genKindPassword: 'Contraseña aleatoria',
	genKindPassphrase: 'Frase de paso',
	genKindKey: 'Clave de API',
	genGenerate: 'Generar',
	genLength: 'Longitud',
	genSymbols: 'Símbolos',
	genWords: 'Palabras',
	genSeparator: 'Separador',
	genSepDash: 'Guion',
	genSepSpace: 'Espacio',
	genSepDot: 'Punto',
	genSepUnderscore: 'Guion bajo',
	genFormat: 'Formato',
	genFormatBase64: 'Base64url',
	genFormatHex: 'Hex',
	genRange: 'De {min} a {max}.',
	genLengthAdjusted: 'Longitud ajustada a {n}.',
	genWordsAdjusted: 'Número de palabras ajustado a {n}.',
	genDone: 'Valor nuevo generado.',
	genUndone: 'Se ha restaurado el texto anterior.',
	codeView: 'Vista de código',
	codeViewLabel: 'Secreto como código con números de línea',
	secretBoxLabel: 'Texto del secreto',
	answerBoxLabel: 'Texto de la respuesta',
	expiresLabel: 'Caduca en',
	viewsLabel: 'Se puede abrir',
	passwordLabel: 'Contraseña',
	passwordOptional: 'opcional',
	passwordMandatory: 'obligatoria',
	passwordShow: 'Mostrar contraseña',
	passwordHide: 'Ocultar contraseña',
	strengthWeak: 'Débil',
	strengthFair: 'Aceptable',
	strengthGood: 'Buena',
	strengthStrong: 'Fuerte',
	passwordRequired:
		'Escribe una contraseña para crear el enlace o desactiva el interruptor de contraseña.',
	passwordHint:
		'La necesitas para crear el enlace y quien lo reciba también la necesitará. Envíasela por otra vía.',
	createButton: 'Crear enlace',
	shortcut: 'o pulsa {keys}',
	creating: 'Cifrando…',
	tooLong: 'El secreto es demasiado largo. Quita unos {n} caracteres.',
	createFailed:
		'No se pudo crear el secreto. Inténtalo de nuevo en un momento.',
	createCancelled: 'Subida cancelada. No se ha compartido nada.',
	backendDown:
		'El servicio no ha podido responder ahora mismo. Inténtalo de nuevo en un momento.',
	networkDown:
		'El servidor no responde. Comprueba la conexión e inténtalo de nuevo.',
	readLost:
		'La conexión se ha cortado antes de recibir la respuesta. Puede que este intento haya gastado una apertura. Comprueba la conexión e inténtalo de nuevo.',
	createRestricted:
		'Crear secretos está restringido a la red de la empresa en esta instancia.',
	tooMany: 'Demasiadas peticiones. Inténtalo de nuevo en {s} segundos.',
	tooManyMinute:
		'Demasiadas peticiones. Inténtalo de nuevo en un minuto aproximadamente.',
	tooManyMinutes:
		'Demasiadas peticiones. Inténtalo de nuevo en unos {n} minutos.',
	attachLabel: 'Adjuntar archivos',
	attachButton: 'Añadir archivos',
	attachDrop: 'Suelta los archivos aquí',
	attachHint: 'Hasta {count} archivos, {maxSize} cada uno. Total {maxTotal}.',
	attachRemove: 'Quitar {name}',
	attachCountZero: 'No hay archivos adjuntos.',
	attachCountOne: '1 archivo adjunto.',
	attachCountMany: '{n} archivos adjuntos.',
	fileTooBig: '{name} es demasiado grande. El límite es {size}.',
	fileTooMany: 'Demasiados archivos. El límite es {count}.',
	totalTooBig: 'El tamaño total supera el límite. Quita algunos archivos.',
	fileDone: '{name}: {done} de {total}',
	uploadProgress: 'Progreso de la subida',
	uploadingFile: 'Subiendo {name}…',
	finishing: 'Terminando…',
	filesRevealed: 'Tus archivos',
	download: 'Descargar',
	downloadFile: 'Descargar {name}',
	downloading: 'Descargando…',
	downloadDone: 'Descargado',

	hour: '1 hora',
	hours: '{n} horas',
	day: '1 día',
	days: '{n} días',
	week: '1 semana',
	once: '1 vez',
	times: '{n} veces',

	readyTitle: 'Tu enlace está listo',
	readyLead:
		'Cualquiera con este enlace puede abrir el secreto {views}. Caduca {when}.',
	readyLeadPassword:
		'Quien tenga este enlace y la contraseña puede abrir el secreto {views}. Caduca {when}.',
	readyPasswordHint: 'Envía la contraseña por otra vía; aquí ya no se muestra.',
	readyOnce: 'una vez',
	readyTimes: '{n} veces',
	copy: 'Copiar',
	copied: 'Copiado',
	copyFailed: 'Pulsa {key}+C para copiar',
	copyFailedTouch: 'Copia el texto seleccionado',
	copyLink: 'Enlace para enviar',
	splitTitle: 'Envía el enlace y la clave por separado',
	splitLead:
		'Más seguro: manda cada uno por un canal distinto, por ejemplo el enlace por correo y la clave por chat.',
	linkNoKey: 'Enlace sin clave',
	keyOnly: 'Clave',
	manageTitle: 'Enlace privado para ti',
	manageLead:
		'Guarda este enlace privado para ver si se ha leído o para borrarlo. Solo se muestra una vez.',
	newSecret: 'Compartir otro secreto',
	// Entregar el enlace: el QR para un móvil, el correo para una bandeja.
	showQr: 'Ver QR',
	qrAlt: 'Código QR del enlace',
	qrHint:
		'El código lleva el enlace completo, con la clave: apunta la cámara del móvil y el secreto se abre ahí.',
	shareByEmail: 'Enviar por correo',
	emailSubject: 'Un secreto para ti',
	emailIntro: 'Te he compartido un secreto. Abre este enlace para leerlo:',
	emailNote: 'El enlace funciona para el número de veces que elegí.',
	emailPasswordNote: 'Te pedirá una contraseña, que te envío aparte.',
	emailHint:
		'Tu proveedor de correo verá este enlace. Para un secreto delicado, envía el enlace y la clave por separado.',
	rememberLabel: 'Recordar en este dispositivo',
	rememberHint:
		'Añade el enlace de gestión a este navegador. El enlace del secreto y la clave no se guardan nunca.',

	// Enlaces recientes en este dispositivo (opcional, solo enlaces de gestión).
	recentLink: 'Recientes',
	recentTitle: 'Enlaces recientes en este dispositivo',
	recentLead:
		'Los enlaces de gestión guardados en este navegador, con su estado actual.',
	recentNote:
		'Cualquiera que use este navegador puede ver estos enlaces y abrir su página de gestión: muestra si un secreto se leyó y permite borrarlo. Nunca abre el secreto.',
	recentEmpty: 'Todavía no hay enlaces guardados en este dispositivo.',
	recentManage: 'Gestionar',
	recentManageRow: 'Gestionar enlace {n}, creado el {date}',
	recentRemove: 'Quitar',
	recentRemoveRow: 'Quitar enlace {n}, creado el {date}',
	recentClearAll: 'Vaciar la lista',
	undo: 'Deshacer',
	recentRemoved: 'Se ha quitado el enlace.',
	recentCleared: 'Se ha vaciado la lista.',
	recentRestored: 'Se ha restaurado la lista.',
	recentStatusFailed: 'Estado no disponible',

	revealTitle: 'Alguien ha compartido un secreto contigo',
	revealLead:
		'Alguien te ha enviado un secreto a través de {name}. Se puede abrir {views}; cada apertura gasta una vista, así que ábrelo cuando vayas a guardarlo.',
	revealOnceLeft: 'una sola vez',
	revealTimesLeft: '{n} veces más',
	filesNoticeOne: 'Incluye 1 archivo, unos {size} en total.',
	filesNotice: 'Incluye {n} archivos, unos {size} en total.',
	filesDownloadBefore:
		'Los archivos se pueden descargar durante 10 minutos después de revelar el secreto, o hasta que caduque el {when}.',
	answerFilesDownloadBefore:
		'Si la respuesta incluye archivos, se pueden descargar durante 10 minutos después de abrirla.',
	filesDownloadUntil:
		'Los archivos se pueden descargar hasta el {when} (10 minutos después de revelar).',
	filesDownloadSoon: 'Los archivos se pueden descargar durante 1 minuto más.',
	filesDownloadEnding:
		'Los archivos se pueden descargar durante menos de un minuto.',
	filesDownloadOver:
		'El tiempo de descarga ha terminado. Los archivos solo se pueden descargar en los 10 minutos siguientes a revelar el secreto.',
	answerFilesDownloadOver:
		'El tiempo de descarga ha terminado. Los archivos solo se pueden descargar en los 10 minutos siguientes a abrir la respuesta.',
	revealButton: 'Revelar secreto',
	tooLargeNoFSA:
		'Estos archivos son demasiado grandes para abrirlos en este navegador. Usa Chrome, Edge u otro navegador Chromium de escritorio o Android.',
	revealing: 'Descifrando…',
	passwordNeeded: 'Este secreto está protegido con contraseña.',
	passwordWrong: 'Esa contraseña no ha funcionado. Revísala y vuelve a probar.',
	keyNeeded:
		'Escribe la clave que te han enviado por separado. Si te enviaron un único enlace completo, ábrelo de nuevo desde tu mensaje.',
	reopenTitle: 'Abre el enlace de nuevo',
	reopenLead:
		'Esta página ya no tiene la clave que venía con el enlace. Abre de nuevo el enlace original desde tu mensaje.',
	reopenPrivateLead:
		'Esta página ya no tiene la clave que venía con el enlace. Ábrelo de nuevo desde donde lo guardaste.',
	keyLabel: 'Clave',
	keyPlaceholder: '43 caracteres',
	keyContinue: 'Continuar',
	keyInvalid: 'Eso no parece una clave de sealbox. Tiene 43 caracteres.',
	keyOtherSecret:
		'Ese enlace es de otro secreto. Pega solo la clave de este enlace o abre el otro enlace.',
	secretRevealed: 'Aquí tienes tu secreto',
	revealedGone: 'Era la última vista: el secreto se ha borrado del servidor.',
	revealedLeftOne: 'Se puede abrir una vez más hasta que caduque.',
	revealedLeft: 'Se puede abrir {n} veces más hasta que caduque.',
	copySecret: 'Copiar secreto',
	goneTitle: 'Este secreto no está disponible',
	goneLead:
		'Puede que ya se haya abierto, haya caducado o se haya borrado, o que el enlace esté incompleto. Pide uno nuevo a quien te lo envió.',
	checking: 'Comprobando el enlace…',
	notFoundTitle: 'Página no encontrada',
	notFoundLead:
		'No hay ninguna página en esta dirección. Comprueba el enlace o vuelve al inicio.',
	homeLink: 'Ir a la página de inicio',

	// Login UI
	signInTitle: 'Inicia sesión para crear un secreto',
	signInLead:
		'Inicia sesión con tu cuenta de empresa para crear un secreto. Abrir un secreto nunca necesita cuenta.',
	signInButton: 'Iniciar sesión',
	signInGitHub: 'Iniciar sesión con GitHub',
	signOut: 'Cerrar sesión',
	sessionExpired:
		'Tu sesión ha caducado. Vuelve a iniciar sesión para crear el secreto.',

	manageHeading: 'Estado del secreto',
	stateReady: 'Aún sin abrir',
	stateRead: 'Abierto',
	stateReadGone: 'Abierto · borrado del servidor',
	stateOpenedView: 'Abierto · queda 1 apertura',
	stateOpenedViews: 'Abierto · quedan {n} aperturas',
	charsLeft: 'Quedan unos {n} caracteres',
	statePending: 'Creándose',
	stateBurned: 'Borrado',
	stateExpired: 'Caducado',
	viewsLeft: 'Vistas restantes',
	created: 'Creado',
	expires: 'Caduca',
	firstOpened: 'Abierto por primera vez',
	deletedAt: 'Borrado',
	never: 'Todavía no',
	deleteNow: 'Borrar el secreto ahora',
	deleteConfirm: '¿Borrarlo? El enlace dejará de funcionar para todos.',
	deleteFailed:
		'No se pudo borrar el secreto. Inténtalo de nuevo en un momento.',
	deleteUnknown:
		'El servidor no ha respondido, así que puede que el secreto ya esté borrado. Inténtalo otra vez para asegurarte.',
	cancel: 'Cancelar',
	// ConfirmSheet on the manage page.
	holdToDelete: 'Mantén pulsado para borrar',
	holdHint: 'Mantén pulsado Espacio o Intro, o púlsalo dos veces.',
	pressAgainToDelete: 'Pulsa otra vez para borrar',
	deleting: 'Borrando…',
	deleted: 'El secreto se ha borrado.',
	titleDeleted: 'Secreto borrado',
	deletedLead:
		'El secreto ya no está en el servidor, así que ninguno de los dos enlaces funciona. Puedes compartir otro secreto.',
	manageGone: 'Este enlace de gestión ya no es válido o está incompleto.',
	refresh: 'Actualizar',
	// ActionButton feedback on the manage page.
	refreshSaved: 'Actualizado',
	refreshFailed: 'No se pudo actualizar',

	requestInstead: 'Pedir un secreto',
	shareInstead: 'Compartir un secreto',
	requestTitle: 'Pide un secreto',
	requestLead:
		'Recibes un enlace para enviar a quien tenga el secreto. La respuesta llega una vez y solo se abre con un enlace privado que tú guardas.',
	createRequestButton: 'Crear petición',
	requestTtlTitle: '¿Cuánto tiempo sigue abierta la petición?',
	requestTtlLead: 'Pasado este tiempo ya nadie puede responder.',
	requestTtlButton: 'Crear los enlaces',
	requestFailed:
		'No se pudo crear la petición. Inténtalo de nuevo en un momento.',
	limitsFailed:
		'No se han podido cargar los límites. Comprueba la conexión e inténtalo de nuevo.',
	requestReadyTitle: 'Tus enlaces de petición están listos',
	requestReadyLead:
		'Dos enlaces: el público para enviar y el privado para guardar.',
	copyPublicLink: 'Enlace público',
	publicLinkLead:
		'Envía este enlace a quien tenga el secreto. Cualquiera con él puede responderte una vez.',
	copyPrivateLink: 'Enlace privado',
	privateLinkLead:
		'Este enlace es la única forma de abrir la respuesta más tarde y no se guarda en ningún sitio. Guárdalo en un lugar seguro.',
	respondTitle: 'Alguien te ha pedido un secreto',
	respondLead:
		'Alguien te ha pedido un secreto a través de {name}. Lo que envíes, texto o archivos, se cifra en este navegador y solo esa persona puede abrirlo.',
	respondButton: 'Enviar respuesta',
	respondFailed:
		'No se pudo enviar la respuesta. Inténtalo de nuevo en un momento.',
	respondGoneTitle: 'Esta petición no está disponible',
	respondGoneLead:
		'Puede que ya la hayan respondido, que haya caducado o que el enlace esté incompleto. Pide uno nuevo a quien te lo envió.',
	respondLocked:
		'El envío ya ha empezado, así que ahora no se puede cambiar la respuesta. Inténtalo de nuevo para terminarlo.',
	respondMaybeSent:
		'Puede que tu respuesta ya haya llegado. Pregunta a quien la pidió antes de enviarla otra vez.',
	respondHeld:
		'Un intento anterior aún retiene esta petición. Espera 2 minutos e inténtalo de nuevo.',
	keyMismatchTitle: 'Este enlace no coincide con la petición',
	keyMismatchLead:
		'Algo ha modificado el enlace al llegar aquí. No se ha enviado nada. No lo uses: pide uno nuevo.',
	sentTitle: 'Enviada',
	sentLead:
		'Solo la persona que lo pidió puede leerlo. Se borra cuando la abra una vez.',
	actionFailed: 'Ha fallado',
	tryAgain: 'Reintentar',
	openTitle: 'Abre la respuesta a tu petición',
	openLead:
		'Si ya han respondido, podrás abrirla una vez y se borra justo después.',
	openButton: 'Abrir la respuesta',
	openGoneTitle: 'Esta respuesta no está disponible',
	openGoneLead:
		'Puede que aún no hayan respondido. También puede que ya se haya abierto o que la petición haya caducado. Puedes abrir este mismo enlace privado más tarde para comprobarlo.',
	checkAgain: 'Comprobar de nuevo',
	brokenTitle: 'Este enlace privado no es válido',
	brokenLead:
		'La respuesta solo se puede abrir con él. Abre el enlace privado exacto que guardaste al crear la petición.',
	answerTitle: 'Aquí tienes tu respuesta',
	answerGone: 'Era la única vista: la respuesta se ha borrado del servidor.',
	copyAnswer: 'Copiar respuesta',
	introWhoTitle: 'Quién ve qué',
	introSample: 'Hola, mundo',
	introYou: 'Tú',
	introYouText: 'Pegas el secreto. Se cifra en este navegador antes de salir.',
	introServer: 'El servidor',
	introServerText:
		'Guarda el texto cifrado, su tamaño aproximado, las fechas y tu IP para limitar los abusos. Nunca la clave, la contraseña ni los nombres de los archivos.',
	introReader: 'Quien lo recibe',
	introReaderText:
		'Abre el enlace, que lleva la clave. Después se borra, o antes si caduca.',
	introAgentTitle: 'O que lo haga tu agente',
	introAgentText:
		'Conecta sealbox por MCP y tu agente podrá enviar un secreto, pedírselo a alguien y usar la respuesta sin leerla.',
	introAgentCopy: 'Copiar la configuración',
	introAgentLink: 'Cómo conectarlo',
	introAgentExample: 'Ejemplo de un agente que pide una contraseña',
	introAgentAsk: '«Pídele a Ana la contraseña de la base de datos y guárdala.»',
	introAgentStep1: 'Crea un enlace para Ana',
	introAgentStep2: 'Guarda su respuesta en un archivo',
	introAgentSees: 'Lo que ve tu agente',
	introAgentNav: 'Usarlo desde tu agente',
	introQ1: '¿Y si alguien abre el enlace antes que la persona indicada?',
	introA1:
		'Quien lo abre primero gasta una vista y, en un enlace de un solo uso, el secreto se borra en cuanto se revela. Envía el enlace y la clave por canales distintos para que solo lo pueda abrir quien lo recibe.',
	introQ2: '¿Puedo recuperarlo?',
	introA2:
		'No: el servidor solo guarda contenido cifrado y nunca tiene la clave, así que un secreto abierto, caducado o borrado no se puede recuperar. Crea un enlace nuevo y vuelve a enviarlo.',
	introQ3: '¿Para qué sirve la contraseña?',
	introA3:
		'Se combina con la clave en tu navegador, así que el enlace por sí solo no abre el secreto. Envíala por otra vía. Si alguien se equivoca al escribirla, el secreto no se borra.',
	introQ4: '¿Puedo instalarlo en mi servidor?',
	introA4Lead: 'Sí, es código abierto y funciona en un contenedor.',
	introA4Link: 'La instalación y la configuración están en el README.',

	theme: 'Tema',
	themePresets: 'Color',
	themeTerminal: 'Terminal',
	themeLacre: 'Lacre',
	themeCiruela: 'Ciruela',
	themeBrand: 'Color de marca',
	themeBlue: 'Azul',
	themeTeal: 'Turquesa',
	themeAmber: 'Ámbar',
	themeViolet: 'Violeta',
	themeCustom: 'Color propio',
	themeAppearance: 'Apariencia',
	themeStyle: 'Estilo',
	themeNeutral: 'Neutro',
	themeMaterial: 'Material',
	themeLight: 'Claro',
	themeDark: 'Oscuro',
	themeSystem: 'Sistema',
}
