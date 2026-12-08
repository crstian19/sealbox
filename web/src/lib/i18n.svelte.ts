// English and Spanish strings for the whole app. Missing keys fall back to
// English, so a partial translation never shows a raw key.

const en = {
	appName: 'sealbox',
	footer: 'Encrypted in your browser',
	language: 'Language',

	createTitle: 'Share a secret',
	createLead:
		'The link works for the number of views you choose, then the secret is deleted. It is encrypted before it leaves this page.',
	// The left column of the calm direction (development preview only).
	calmLead:
		'A secret only the person you send it to can read. Nothing to install, no account to open it.',
	calmBrowser: 'Encrypted in your browser',
	calmBrowserLead: 'The key is made here and never leaves this page.',
	calmServer: 'The server never sees it',
	calmServerLead: 'It keeps a sealed box it has no way to open.',
	calmGone: 'Deleted after reading',
	calmGoneLead: 'When the last view is used, the secret is gone.',
	secretLabel: 'Secret',
	secretPlaceholder: 'Paste a password, a key, a note…',
	expiresLabel: 'Expires after',
	viewsLabel: 'Can be opened',
	passwordLabel: 'Password',
	passwordOptional: 'optional',
	passwordHint: 'The recipient will need it too. Send it another way.',
	createButton: 'Create link',
	shortcut: 'or press {keys}',
	creating: 'Encrypting…',
	tooLong: 'This secret is too long. The limit is {n} characters.',
	createFailed: 'The secret could not be created. Try again in a moment.',
	tooMany: 'Too many requests. Try again in {s} seconds.',
	attachLabel: 'Attach files',
	attachButton: 'Add files',
	attachDrop: 'Drop files here',
	attachHint: 'Up to {count} files, {maxSize} each. Total {maxTotal}.',
	attachRemove: 'Remove {name}',
	fileTooBig: '{name} is too large. The limit is {size}.',
	fileTooMany: 'Too many files. The limit is {count}.',
	totalTooBig: 'The total size is over the limit. Remove some files.',
	fileReadFailed: 'The file could not be read. Try again.',
	uploadFailed: 'The files could not be uploaded. Nothing was shared.',
	updating: 'Encrypting files…',
	fileDone: '{name}: {done} of {total}',
	uploadingFile: 'Uploading {name}…',
	uploadDone: 'Uploaded',
	fileError: 'Something went wrong with the files.',
	filesRevealed: 'Your files',
	downloadFile: 'Download {name}',
	downloading: 'Downloading…',
	downloadDone: 'Downloaded',
	downloadFailed: 'The download failed. Try again.',
	fileSaving: 'Saving {name}…',
	fileSaved: 'Saved',
	fileSaveFailed: 'Could not save {name}.',

	hour: '1 hour',
	hours: '{n} hours',
	day: '1 day',
	days: '{n} days',
	week: '1 week',
	once: '1 time',
	times: '{n} times',

	readyTitle: 'Your link is ready',
	readyLead:
		'Anyone with this link can open the secret {views}. It expires {when}.',
	readyOnce: 'once',
	readyTimes: '{n} times',
	copy: 'Copy',
	copied: 'Copied',
	copyLink: 'Link',
	splitTitle: 'Send the link and the key separately',
	splitLead:
		'Safer: send each through a different channel, for example the link by email and the key by chat.',
	linkNoKey: 'Link without key',
	keyOnly: 'Key',
	manageTitle: 'Manage link',
	manageLead:
		'Keep this private link to see whether the secret was read or to delete it. It is shown only once.',
	newSecret: 'Share another secret',

	revealTitle: 'Someone shared a secret with you',
	revealLead:
		'It can be opened {views}. Once revealed, it may be gone for good, so copy it somewhere safe.',
	revealOnceLeft: 'one more time',
	revealTimesLeft: '{n} more times',
	revealButton: 'Reveal secret',
	tooLargeNoFSA:
		'These files are too large for this browser to open. Use Chrome, Edge or another Chromium browser on desktop or Android.',
	revealing: 'Decrypting…',
	passwordNeeded: 'This secret is protected with a password.',
	passwordWrong: 'That password did not work. Check it and try again.',
	keyNeeded: 'Enter the key you received separately to open this secret.',
	keyLabel: 'Key',
	keyPlaceholder: '43 characters',
	keyContinue: 'Continue',
	keyInvalid: 'That does not look like a sealbox key. It has 43 characters.',
	secretRevealed: 'Here is your secret',
	revealedGone:
		'This was the last view: the secret has been deleted from the server.',
	revealedLeftOne: 'It can be opened one more time until it expires.',
	revealedLeft: 'It can be opened {n} more times until it expires.',
	copySecret: 'Copy secret',
	goneTitle: 'This secret is not available',
	goneLead:
		'It may have been opened already, expired or been deleted, or the link may be incomplete. Ask the sender for a new one.',
	checking: 'Checking the link…',

	// Login UI
	signInTitle: 'Sign in to create a secret',
	signInLead:
		'Sign in with your company account to create a secret. Opening a secret never needs an account.',
	signInButton: 'Sign in',
	signingIn: 'Signing in…',
	signInGitHub: 'Sign in with GitHub',
	signOut: 'Sign out',
	sessionExpired: 'Your session expired. Sign in again to create the secret.',
	manageHeading: 'Secret status',
	stateReady: 'Not opened yet',
	stateRead: 'Opened',
	stateReadGone: 'Opened · deleted from the server',
	stateOpenedView: 'Opened · 1 view left',
	stateOpenedViews: 'Opened · {n} views left',
	charsLeft: '{n} characters left',
	statePending: 'Being created',
	stateBurned: 'Deleted',
	stateExpired: 'Expired',
	viewsLeft: 'Views left',
	created: 'Created',
	expires: 'Expires',
	firstOpened: 'First opened',
	deletedAt: 'Deleted',
	never: 'Not yet',
	deleteNow: 'Delete secret now',
	deleteConfirm: 'Delete it? The link will stop working for everyone.',
	deleteYes: 'Yes, delete it',
	deleteFailed: 'The secret could not be deleted. Try again in a moment.',
	cancel: 'Cancel',
	// ConfirmSheet on the manage page: the sheet heading and the hold key.
	holdToDelete: 'Hold to delete permanently',
	holdHint: 'Press and hold Space or Enter.',
	deleted: 'The secret has been deleted.',
	deletedLead:
		'The secret is gone from the server, so neither link works anymore. You can share another secret now.',
	manageGone: 'This manage link is not valid anymore, or it is incomplete.',
	refresh: 'Refresh',
	// ActionButton feedback on the manage page.
	refreshSaved: 'Updated',
	refreshFailed: 'Refresh failed',

	// Request-a-secret (suite 2): the requester pages and the respond page.
	requestInstead: 'Request a secret instead',
	shareInstead: 'Share a secret instead',
	requestTitle: 'Request a secret',
	requestLead:
		'You get one link to send to whoever has the secret. The answer comes back once and opens only with a private link you keep.',
	createRequestButton: 'Create request',
	requestTtlTitle: 'How long should the request stay open?',
	requestTtlLead: 'After this time nobody can answer anymore.',
	requestTtlButton: 'Create the links',
	requestFailed: 'The request could not be created. Try again in a moment.',
	requestReadyTitle: 'Your request links are ready',
	requestReadyLead:
		'Two links: the public one to send, the private one to keep.',
	copyPublicLink: 'Public link',
	publicLinkLead:
		'Send this link to the person who has the secret. Anyone with it can answer you once.',
	copyPrivateLink: 'Private link',
	privateLinkLead:
		'This link is the only way to open the answer later, and it is not stored anywhere. Keep it somewhere safe.',
	respondTitle: 'Someone asked you for a secret',
	respondLead:
		'Write what they need below, with files if they asked for them. Only the person who asked can open it.',
	respondButton: 'Send response',
	respondFailed: 'The response could not be sent. Try again in a moment.',
	keyMismatchTitle: 'This link does not match the request',
	keyMismatchLead:
		'Something changed the link on its way here. Nothing was sent. Do not use it: ask for a new link.',
	sentTitle: 'Sent',
	sentLead:
		'Only the person who asked can read it. It is deleted after they open it once.',
	tryAgain: 'Try again',
	openTitle: 'Someone answered your request',
	openLead: 'The answer can be opened once and is deleted right after.',
	openButton: 'Reveal answer',
	openGoneTitle: 'This answer is not available',
	openGoneLead:
		'It may not have been answered yet, may have been opened already, or the request may have expired.',
	brokenTitle: 'This private link is not valid',
	brokenLead:
		'The answer can only be opened with it. Open the exact private link you kept when you created the request.',
	answerTitle: 'Here is your answer',
	copyAnswer: 'Copy answer',

	// Theme picker (Material You dynamic colour).
	theme: 'Theme',
	themePresets: 'Colour',
	themeBrand: 'Brand colour',
	themeBlue: 'Blue',
	themeTeal: 'Teal',
	themeGreen: 'Green',
	themeAmber: 'Amber',
	themeOrange: 'Orange',
	themeRose: 'Rose',
	themeViolet: 'Violet',
	themeCustom: 'Custom colour',
	themeAppearance: 'Appearance',
	themeLight: 'Light',
	themeDark: 'Dark',
	themeSystem: 'System',
} as const

/** I18nKey names one string of the dictionary. */
export type I18nKey = keyof typeof en

const es: Partial<Record<I18nKey, string>> = {
	footer: 'Cifrado en tu navegador',
	language: 'Idioma',

	createTitle: 'Comparte un secreto',
	createLead:
		'El enlace sirve las veces que elijas y después el secreto se borra. Se cifra antes de salir de esta página.',
	// La columna izquierda de la dirección calmada (solo vista previa).
	calmLead:
		'Un secreto que solo puede leer la persona a la que se lo envías. Sin instalar nada y sin cuenta para abrirlo.',
	calmBrowser: 'Cifrado en tu navegador',
	calmBrowserLead: 'La clave se crea aquí y no sale de esta página.',
	calmServer: 'El servidor nunca lo ve',
	calmServerLead: 'Guarda una caja cerrada que no puede abrir.',
	calmGone: 'Se borra al leerlo',
	calmGoneLead: 'Cuando se usa la última vista, el secreto desaparece.',
	secretLabel: 'Secreto',
	secretPlaceholder: 'Pega una contraseña, una clave, una nota…',
	expiresLabel: 'Caduca en',
	viewsLabel: 'Se puede abrir',
	passwordLabel: 'Contraseña',
	passwordOptional: 'opcional',
	passwordHint:
		'Quien lo reciba también la necesitará. Envíasela por otra vía.',
	createButton: 'Crear enlace',
	shortcut: 'o pulsa {keys}',
	creating: 'Cifrando…',
	tooLong: 'El secreto es demasiado largo. El límite es de {n} caracteres.',
	createFailed:
		'No se pudo crear el secreto. Inténtalo de nuevo en un momento.',
	tooMany: 'Demasiadas peticiones. Inténtalo de nuevo en {s} segundos.',
	attachLabel: 'Adjuntar archivos',
	attachButton: 'Añadir archivos',
	attachDrop: 'Suelta los archivos aquí',
	attachHint: 'Hasta {count} archivos, {maxSize} cada uno. Total {maxTotal}.',
	attachRemove: 'Quitar {name}',
	fileTooBig: '{name} es demasiado grande. El límite es {size}.',
	fileTooMany: 'Demasiados archivos. El límite es {count}.',
	totalTooBig: 'El tamaño total supera el límite. Quita algunos archivos.',
	fileReadFailed: 'No se pudo leer el archivo. Inténtalo de nuevo.',
	uploadFailed: 'No se pudieron subir los archivos. No se ha compartido nada.',
	updating: 'Cifrando archivos…',
	fileDone: '{name}: {done} de {total}',
	uploadingFile: 'Subiendo {name}…',
	uploadDone: 'Subido',
	fileError: 'Algo ha fallado con los archivos.',
	filesRevealed: 'Tus archivos',
	downloadFile: 'Descargar {name}',
	downloading: 'Descargando…',
	downloadDone: 'Descargado',
	downloadFailed: 'La descarga ha fallado. Inténtalo de nuevo.',
	fileSaving: 'Guardando {name}…',
	fileSaved: 'Guardado',
	fileSaveFailed: 'No se pudo guardar {name}.',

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
	readyOnce: 'una vez',
	readyTimes: '{n} veces',
	copy: 'Copiar',
	copied: 'Copiado',
	copyLink: 'Enlace',
	splitTitle: 'Envía el enlace y la clave por separado',
	splitLead:
		'Más seguro: manda cada uno por un canal distinto, por ejemplo el enlace por correo y la clave por chat.',
	linkNoKey: 'Enlace sin clave',
	keyOnly: 'Clave',
	manageTitle: 'Enlace de gestión',
	manageLead:
		'Guarda este enlace privado para ver si se ha leído o para borrarlo. Solo se muestra una vez.',
	newSecret: 'Compartir otro secreto',

	revealTitle: 'Alguien ha compartido un secreto contigo',
	revealLead:
		'Se puede abrir {views}. Al revelarlo puede desaparecer para siempre, así que cópialo en un lugar seguro.',
	revealOnceLeft: 'una vez más',
	revealTimesLeft: '{n} veces más',
	revealButton: 'Revelar secreto',
	tooLargeNoFSA:
		'Estos archivos son demasiado grandes para abrirlos en este navegador. Usa Chrome, Edge u otro navegador Chromium de escritorio o Android.',
	revealing: 'Descifrando…',
	passwordNeeded: 'Este secreto está protegido con contraseña.',
	passwordWrong: 'Esa contraseña no ha funcionado. Revísala y vuelve a probar.',
	keyNeeded:
		'Escribe la clave que te han enviado por separado para abrir este secreto.',
	keyLabel: 'Clave',
	keyPlaceholder: '43 caracteres',
	keyContinue: 'Continuar',
	keyInvalid: 'Eso no parece una clave de sealbox. Tiene 43 caracteres.',
	secretRevealed: 'Aquí tienes tu secreto',
	revealedGone: 'Era la última vista: el secreto se ha borrado del servidor.',
	revealedLeftOne: 'Se puede abrir una vez más hasta que caduque.',
	revealedLeft: 'Se puede abrir {n} veces más hasta que caduque.',
	copySecret: 'Copiar secreto',
	goneTitle: 'Este secreto no está disponible',
	goneLead:
		'Puede que ya se haya abierto, haya caducado o se haya borrado, o que el enlace esté incompleto. Pide uno nuevo a quien te lo envió.',
	checking: 'Comprobando el enlace…',

	// Login UI
	signInTitle: 'Inicia sesión para crear un secreto',
	signInLead:
		'Inicia sesión con tu cuenta de empresa para crear un secreto. Abrir un secreto nunca necesita cuenta.',
	signInButton: 'Iniciar sesión',
	signingIn: 'Iniciando sesión…',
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
	charsLeft: 'Quedan {n} caracteres',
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
	deleteYes: 'Sí, borrarlo',
	cancel: 'Cancelar',
	// ConfirmSheet on the manage page.
	holdToDelete: 'Mantén pulsado para borrar definitivamente',
	holdHint: 'Mantén pulsado Espacio o Intro.',
	deleted: 'El secreto se ha borrado.',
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
		'Escribe abajo lo que necesita. Solo la persona que lo pidió puede abrirlo.',
	respondButton: 'Enviar respuesta',
	respondFailed:
		'No se pudo enviar la respuesta. Inténtalo de nuevo en un momento.',
	keyMismatchTitle: 'Este enlace no coincide con la petición',
	keyMismatchLead:
		'Algo ha modificado el enlace al llegar aquí. No se ha enviado nada. No lo uses: pide uno nuevo.',
	sentTitle: 'Enviada',
	sentLead:
		'Solo la persona que lo pidió puede leerlo. Se borra cuando la abra una vez.',
	tryAgain: 'Reintentar',
	openTitle: 'Alguien ha respondido a tu petición',
	openLead: 'La respuesta se puede abrir una vez y se borra justo después.',
	openButton: 'Revelar respuesta',
	openGoneTitle: 'Esta respuesta no está disponible',
	openGoneLead:
		'Puede que aún no la hayan respondido, que ya se haya abierto o que la petición haya caducado.',
	brokenTitle: 'Este enlace privado no es válido',
	brokenLead:
		'La respuesta solo se puede abrir con él. Abre el enlace privado exacto que guardaste al crear la petición.',
	answerTitle: 'Aquí tienes tu respuesta',
	copyAnswer: 'Copiar respuesta',

	// Theme picker (Material You dynamic colour).
	theme: 'Tema',
	themePresets: 'Color',
	themeBrand: 'Color de marca',
	themeBlue: 'Azul',
	themeTeal: 'Turquesa',
	themeGreen: 'Verde',
	themeAmber: 'Ámbar',
	themeOrange: 'Naranja',
	themeRose: 'Rosa',
	themeViolet: 'Violeta',
	themeCustom: 'Color propio',
	themeAppearance: 'Apariencia',
	themeLight: 'Claro',
	themeDark: 'Oscuro',
	themeSystem: 'Sistema',
}

export type Lang = 'en' | 'es'

function initialLang(): Lang {
	try {
		const saved = localStorage.getItem('sealbox.lang')
		if (saved === 'en' || saved === 'es') return saved
	} catch {
		// Storage can be blocked; fall through to the browser language.
	}
	return typeof navigator !== 'undefined' &&
		navigator.language.toLowerCase().startsWith('es')
		? 'es'
		: 'en'
}

export const i18n = $state({ lang: initialLang() as Lang })

export function setLang(lang: Lang): void {
	i18n.lang = lang
	document.documentElement.lang = lang
	try {
		localStorage.setItem('sealbox.lang', lang)
	} catch {
		// Not persisting the choice is fine.
	}
}

/** t returns the string for key in the current language, filling {name} slots. */
export function t(
	key: I18nKey,
	vars: Record<string, string | number> = {},
): string {
	const table = i18n.lang === 'es' ? es : {}
	const s: string = (table as Record<string, string>)[key] ?? en[key]
	return s.replace(/\{(\w+)\}/g, (_, name: string) => String(vars[name] ?? ''))
}

/** duration renders an expiry choice in seconds as words. */
export function duration(seconds: number): string {
	const h = seconds / 3600
	if (h < 24) return h === 1 ? t('hour') : t('hours', { n: h })
	const d = h / 24
	if (d === 7) return t('week')
	return d === 1 ? t('day') : t('days', { n: d })
}
