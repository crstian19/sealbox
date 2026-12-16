// French. Typed against en, so a missing key is a type error.

import type { en } from './en'

export const fr: Record<keyof typeof en, string> = {
	footer: 'Chiffré dans votre navigateur',
	language: 'Langue',
	skipToContent: 'Aller au contenu principal',
	headerNav: 'Site',
	leaveConfirm:
		'Quitter cette page ? Son contenu n’est enregistré nulle part ailleurs et sera perdu.',

	createTitle: 'Partagez un secret',
	createLead:
		'Le lien fonctionne le nombre de fois que vous choisissez, puis le secret est supprimé. Il est chiffré avant de quitter cette page.',
	secretLabel: 'Secret',
	secretPlaceholder: 'Collez un mot de passe, une clé, une note…',
	genKind: 'Type de valeur',
	genKindPassword: 'Mot de passe aléatoire',
	genKindPassphrase: 'Phrase secrète',
	genKindKey: 'Clé d’API',
	genGenerate: 'Générer',
	genLength: 'Longueur',
	genSymbols: 'Symboles',
	genWords: 'Mots',
	genSeparator: 'Séparateur',
	genSepDash: 'Tiret',
	genSepSpace: 'Espace',
	genSepDot: 'Point',
	genSepUnderscore: 'Tiret bas',
	genFormat: 'Format',
	genFormatBase64: 'Base64url',
	genFormatHex: 'Hex',
	genRange: 'De {min} à {max}.',
	genLengthAdjusted: 'Longueur ajustée à {n}.',
	genWordsAdjusted: 'Nombre de mots ajusté à {n}.',
	genDone: 'Nouvelle valeur générée.',
	genUndone: 'Le texte précédent a été restauré.',
	codeView: 'Vue code',
	codeViewLabel: 'Secret en code avec numéros de ligne',
	secretBoxLabel: 'Texte du secret',
	answerBoxLabel: 'Texte de la réponse',
	expiresLabel: 'Expire après',
	viewsLabel: 'Peut être ouvert',
	passwordLabel: 'Mot de passe',
	passwordOptional: 'facultatif',
	passwordMandatory: 'obligatoire',
	passwordShow: 'Afficher le mot de passe',
	passwordHide: 'Masquer le mot de passe',
	strengthWeak: 'Faible',
	strengthFair: 'Moyen',
	strengthGood: 'Bon',
	strengthStrong: 'Fort',
	passwordRequired:
		'Saisissez un mot de passe pour créer le lien, ou désactivez l’interrupteur du mot de passe.',
	passwordHint:
		'Vous en avez besoin pour créer le lien et le destinataire en aura besoin aussi. Envoyez-le par un autre canal.',
	createButton: 'Créer le lien',
	shortcut: 'ou appuyez sur {keys}',
	creating: 'Chiffrement…',
	tooLong: 'Ce secret est trop long. Retirez environ {n} caractères.',
	createFailed: 'Le secret n’a pas pu être créé. Réessayez dans un instant.',
	createCancelled: 'Envoi annulé. Rien n’a été partagé.',
	backendDown:
		'Le service n’a pas pu répondre pour le moment. Réessayez dans un instant.',
	networkDown: 'Le serveur ne répond pas. Vérifiez la connexion et réessayez.',
	readLost:
		'La connexion a été coupée avant l’arrivée de la réponse. Cet essai a peut-être utilisé une ouverture. Vérifiez la connexion et réessayez.',
	createRestricted:
		'Sur cette instance, la création de secrets est réservée au réseau de l’entreprise.',
	tooMany: 'Trop de requêtes. Réessayez dans {s} secondes.',
	tooManyMinute: 'Trop de requêtes. Réessayez dans environ 1 minute.',
	tooManyMinutes: 'Trop de requêtes. Réessayez dans environ {n} minutes.',
	attachLabel: 'Joindre des fichiers',
	attachButton: 'Ajouter des fichiers',
	attachDrop: 'Déposez les fichiers ici',
	attachHint: 'Jusqu’à {count} fichiers, {maxSize} chacun. Total {maxTotal}.',
	attachRemove: 'Retirer {name}',
	attachCountZero: 'Aucun fichier joint.',
	attachCountOne: '1 fichier joint.',
	attachCountMany: '{n} fichiers joints.',
	fileTooBig: '{name} est trop volumineux. La limite est de {size}.',
	fileTooMany: 'Trop de fichiers. La limite est de {count}.',
	totalTooBig: 'La taille totale dépasse la limite. Retirez quelques fichiers.',
	fileDone: '{name} : {done} sur {total}',
	uploadProgress: 'Progression de l’envoi',
	uploadingFile: 'Envoi de {name}…',
	finishing: 'Finalisation…',
	filesRevealed: 'Vos fichiers',
	download: 'Télécharger',
	downloadFile: 'Télécharger {name}',
	downloading: 'Téléchargement…',
	downloadDone: 'Téléchargé',

	hour: '1 heure',
	hours: '{n} heures',
	day: '1 jour',
	days: '{n} jours',
	week: '1 semaine',
	once: '1 fois',
	times: '{n} fois',

	readyTitle: 'Votre lien est prêt',
	readyLead:
		'Toute personne ayant ce lien peut ouvrir le secret {views}. Il expire le {when}.',
	readyLeadPassword:
		'Toute personne ayant ce lien et le mot de passe peut ouvrir le secret {views}. Il expire le {when}.',
	readyPasswordHint:
		'Envoyez le mot de passe par un autre canal ; il n’est plus affiché ici.',
	readyOnce: 'une fois',
	readyTimes: '{n} fois',
	copy: 'Copier',
	copied: 'Copié',
	copyFailed: 'Appuyez sur {key}+C pour copier',
	copyFailedTouch: 'Copiez le texte sélectionné',
	copyLink: 'Lien à envoyer',
	splitTitle: 'Envoyez le lien et la clé séparément',
	splitLead:
		'Plus sûr : envoyez chacun par un canal différent, par exemple le lien par e-mail et la clé par messagerie.',
	linkNoKey: 'Lien sans clé',
	keyOnly: 'Clé',
	manageTitle: 'Lien de gestion',
	manageLead:
		'Conservez ce lien privé pour voir si le secret a été lu ou pour le supprimer. Il n’est affiché qu’une fois.',
	newSecret: 'Partager un autre secret',
	// Remettre le lien : le QR pour un téléphone, le mailto pour une boîte.
	showQr: 'Afficher le QR',
	qrAlt: 'Code QR du lien',
	qrHint:
		'Le code porte le lien entier, clé comprise : visez-le avec l’appareil photo d’un téléphone et le secret s’ouvre là-bas.',
	shareByEmail: 'Envoyer par e-mail',
	emailSubject: 'Un secret pour vous',
	emailIntro: 'Je vous ai partagé un secret. Ouvrez ce lien pour le lire :',
	emailNote: 'Le lien fonctionne pour le nombre de vues que j’ai choisi.',
	emailPasswordNote:
		'Il vous demandera un mot de passe, que je vous envoie séparément.',
	emailHint:
		'Votre fournisseur de messagerie verra ce lien. Pour un secret sensible, envoyez le lien et la clé séparément.',
	rememberLabel: 'Mémoriser sur cet appareil',
	rememberHint:
		'Ajoute le lien de gestion à ce navigateur. Le lien du secret et la clé ne sont jamais enregistrés.',

	// Liens récents sur cet appareil (facultatif, liens de gestion seulement).
	recentLink: 'Récents',
	recentTitle: 'Liens récents sur cet appareil',
	recentLead:
		'Les liens de gestion conservés dans ce navigateur, avec leur état actuel.',
	recentNote:
		'Toute personne qui utilise ce navigateur voit ces liens et peut ouvrir leur page de gestion : elle indique si un secret a été lu et permet de le supprimer. Elle n’ouvre jamais le secret.',
	recentEmpty: 'Aucun lien enregistré sur cet appareil pour l’instant.',
	recentManage: 'Gérer',
	recentManageRow: 'Gérer le lien {n}, créé le {date}',
	recentRemove: 'Retirer',
	recentRemoveRow: 'Supprimer le lien {n}, créé le {date}',
	recentClearAll: 'Vider la liste',
	undo: 'Annuler',
	recentRemoved: 'Le lien a été retiré.',
	recentCleared: 'La liste a été vidée.',
	recentRestored: 'La liste a été restaurée.',
	recentStatusFailed: 'État indisponible',

	revealTitle: 'Quelqu’un vous a partagé un secret',
	revealLead:
		'Quelqu’un vous a envoyé un secret via {name}. Il peut être ouvert {views} ; chaque ouverture consomme une vue, alors ouvrez-le quand vous êtes prêt à l’enregistrer.',
	revealOnceLeft: 'une seule fois',
	revealTimesLeft: '{n} fois de plus',
	filesNoticeOne: 'Comprend 1 fichier, environ {size} au total.',
	filesNotice: 'Comprend {n} fichiers, environ {size} au total.',
	filesDownloadBefore:
		'Les fichiers peuvent être téléchargés pendant 10 minutes après la révélation du secret, ou jusqu’à son expiration le {when}.',
	answerFilesDownloadBefore:
		'Si la réponse contient des fichiers, ils peuvent être téléchargés pendant 10 minutes après son ouverture.',
	filesDownloadUntil:
		'Les fichiers peuvent être téléchargés jusqu’au {when} (10 minutes après la révélation).',
	filesDownloadSoon:
		'Les fichiers peuvent encore être téléchargés pendant 1 minute.',
	filesDownloadEnding:
		'Les fichiers peuvent encore être téléchargés pendant moins d’une minute.',
	filesDownloadOver:
		'Le délai de téléchargement est écoulé. Les fichiers ne peuvent être téléchargés que dans les 10 minutes qui suivent la révélation du secret.',
	answerFilesDownloadOver:
		'Le délai de téléchargement est écoulé. Les fichiers ne peuvent être téléchargés que dans les 10 minutes qui suivent l’ouverture de la réponse.',
	revealButton: 'Révéler le secret',
	tooLargeNoFSA:
		'Ces fichiers sont trop volumineux pour ce navigateur. Utilisez Chrome, Edge ou un autre navigateur Chromium sur ordinateur ou Android.',
	revealing: 'Déchiffrement…',
	passwordNeeded: 'Ce secret est protégé par un mot de passe.',
	passwordWrong:
		'Ce mot de passe n’a pas fonctionné. Vérifiez-le et réessayez.',
	keyNeeded:
		'Saisissez la clé reçue séparément. Si vous avez reçu un seul lien complet, rouvrez-le depuis votre message.',
	reopenTitle: 'Ouvrez à nouveau le lien',
	reopenLead:
		'Cette page n’a plus la clé fournie avec le lien. Rouvrez le lien d’origine depuis votre message.',
	reopenPrivateLead:
		'Cette page n’a plus la clé fournie avec le lien. Rouvrez-le depuis l’endroit où vous l’avez conservé.',
	keyLabel: 'Clé',
	keyPlaceholder: '43 caractères',
	keyContinue: 'Continuer',
	keyInvalid:
		'Cela ne ressemble pas à une clé sealbox. Elle comporte 43 caractères.',
	keyOtherSecret:
		'Ce lien concerne un autre secret. Collez uniquement la clé de ce lien, ou ouvrez l’autre lien.',
	secretRevealed: 'Voici votre secret',
	revealedGone:
		'C’était la dernière ouverture : le secret a été supprimé du serveur.',
	revealedLeftOne: 'Il peut être ouvert une fois de plus avant d’expirer.',
	revealedLeft: 'Il peut être ouvert {n} fois de plus avant d’expirer.',
	copySecret: 'Copier le secret',
	goneTitle: 'Ce secret n’est pas disponible',
	goneLead:
		'Il a peut-être déjà été ouvert, il a expiré, il a été supprimé ou le lien est incomplet. Demandez-en un nouveau à l’expéditeur.',
	checking: 'Vérification du lien…',
	notFoundTitle: 'Page introuvable',
	notFoundLead:
		'Aucune page à cette adresse. Vérifiez le lien ou revenez à l’accueil.',
	homeLink: 'Retour à l’accueil',

	signInTitle: 'Connectez-vous pour créer un secret',
	signInLead:
		'Connectez-vous avec votre compte d’entreprise pour créer un secret. Ouvrir un secret ne demande jamais de compte.',
	signInButton: 'Se connecter',
	signInGitHub: 'Se connecter avec GitHub',
	signOut: 'Se déconnecter',
	sessionExpired:
		'Votre session a expiré. Reconnectez-vous pour créer le secret.',
	manageHeading: 'État du secret',
	stateReady: 'Pas encore ouvert',
	stateRead: 'Ouvert',
	stateReadGone: 'Ouvert · supprimé du serveur',
	stateOpenedView: 'Ouvert · 1 ouverture restante',
	stateOpenedViews: 'Ouvert · {n} ouvertures restantes',
	charsLeft: 'Environ {n} caractères restants',
	statePending: 'En cours de création',
	stateBurned: 'Supprimé',
	stateExpired: 'Expiré',
	viewsLeft: 'Ouvertures restantes',
	created: 'Créé',
	expires: 'Expire',
	firstOpened: 'Première ouverture',
	deletedAt: 'Supprimé',
	never: 'Pas encore',
	deleteNow: 'Supprimer maintenant',
	deleteConfirm:
		'Le supprimer ? Le lien cessera de fonctionner pour tout le monde.',
	deleteFailed:
		'Le secret n’a pas pu être supprimé. Réessayez dans un instant.',
	deleteUnknown:
		'Le serveur n’a pas répondu : le secret est peut-être déjà supprimé. Réessayez pour en être sûr.',
	cancel: 'Annuler',
	holdToDelete: 'Maintenez pour supprimer',
	holdHint: 'Maintenez Espace ou Entrée, ou appuyez deux fois.',
	pressAgainToDelete: 'Appuyez encore pour supprimer',
	deleting: 'Suppression…',
	deleted: 'Le secret a été supprimé.',
	titleDeleted: 'Secret supprimé',
	deletedLead:
		'Le secret a disparu du serveur : aucun des deux liens ne fonctionne plus. Vous pouvez partager un autre secret.',
	manageGone: 'Ce lien de gestion n’est plus valide ou il est incomplet.',
	refresh: 'Actualiser',
	refreshSaved: 'Actualisé',
	refreshFailed: 'Actualisation impossible',

	requestInstead: 'Demander un secret',
	shareInstead: 'Partager un secret',
	requestTitle: 'Demander un secret',
	requestLead:
		'Vous obtenez un lien à envoyer à la personne qui a le secret. La réponse revient une fois et ne s’ouvre qu’avec un lien privé que vous conservez.',
	createRequestButton: 'Créer la demande',
	requestTtlTitle: 'Combien de temps la demande reste-t-elle ouverte ?',
	requestTtlLead: 'Passé ce délai, plus personne ne peut répondre.',
	requestTtlButton: 'Créer les liens',
	requestFailed: 'La demande n’a pas pu être créée. Réessayez dans un instant.',
	limitsFailed:
		'Les limites n’ont pas pu être chargées. Vérifiez la connexion et réessayez.',
	requestReadyTitle: 'Vos liens de demande sont prêts',
	requestReadyLead: 'Deux liens : le public à envoyer, le privé à conserver.',
	copyPublicLink: 'Lien public',
	publicLinkLead:
		'Envoyez ce lien à la personne qui a le secret. Quiconque le possède peut vous répondre une fois.',
	copyPrivateLink: 'Lien privé',
	privateLinkLead:
		'Ce lien est le seul moyen d’ouvrir la réponse plus tard, et il n’est stocké nulle part. Conservez-le en lieu sûr.',
	respondTitle: 'Quelqu’un vous a demandé un secret',
	respondLead:
		'Quelqu’un vous a demandé un secret via {name}. Ce que vous envoyez, texte ou fichiers, est chiffré dans ce navigateur, et seule cette personne peut l’ouvrir.',
	respondButton: 'Envoyer la réponse',
	respondFailed:
		'La réponse n’a pas pu être envoyée. Réessayez dans un instant.',
	respondGoneTitle: 'Cette demande n’est pas disponible',
	respondGoneLead:
		'Elle a peut-être déjà reçu une réponse, elle a expiré ou le lien est incomplet. Demandez-en un nouveau à la personne qui vous l’a envoyé.',
	respondLocked:
		'L’envoi a commencé, la réponse ne peut donc plus changer. Réessayez pour le terminer.',
	respondMaybeSent:
		'Votre réponse est peut-être déjà arrivée. Demandez à la personne concernée avant de la renvoyer.',
	respondHeld:
		'Un essai précédent bloque encore cette demande. Attendez 2 minutes et réessayez.',
	keyMismatchTitle: 'Ce lien ne correspond pas à la demande',
	keyMismatchLead:
		'Quelque chose a modifié le lien en chemin. Rien n’a été envoyé. Ne l’utilisez pas : demandez un nouveau lien.',
	sentTitle: 'Envoyé',
	sentLead:
		'Seule la personne qui a fait la demande peut le lire. Il est supprimé après une ouverture.',
	actionFailed: 'Échec',
	tryAgain: 'Réessayer',
	openTitle: 'Ouvrez la réponse à votre demande',
	openLead:
		'Si quelqu’un a répondu, vous pourrez l’ouvrir une fois ; elle est supprimée juste après.',
	openButton: 'Ouvrir la réponse',
	openGoneTitle: 'Cette réponse n’est pas disponible',
	openGoneLead:
		'Elle n’a peut-être pas encore de réponse. Elle a peut-être aussi déjà été ouverte ou la demande a expiré. Vous pouvez rouvrir ce même lien privé plus tard pour vérifier.',
	checkAgain: 'Vérifier à nouveau',
	brokenTitle: 'Ce lien privé n’est pas valide',
	brokenLead:
		'La réponse ne s’ouvre qu’avec lui. Ouvrez exactement le lien privé que vous avez conservé en créant la demande.',
	answerTitle: 'Voici votre réponse',
	answerGone:
		'C’était la seule ouverture : la réponse a été supprimée du serveur.',
	copyAnswer: 'Copier la réponse',
	introWhoTitle: 'Qui voit quoi',
	introSample: 'Bonjour le monde',
	introYou: 'Vous',
	introYouText:
		'Vous collez le secret. Il est chiffré dans ce navigateur avant de partir.',
	introServer: 'Le serveur',
	introServerText:
		'Il garde le texte chiffré, sa taille approximative, les dates et votre adresse IP pour limiter les abus. Jamais la clé, le mot de passe ni les noms des fichiers.',
	introReader: 'La personne qui le reçoit',
	introReaderText:
		'Elle ouvre le lien, qui contient la clé. Il est ensuite supprimé, ou plus tôt s’il expire.',
	introAgentTitle: 'Ou confiez-le à votre agent',
	introAgentText:
		'Connectez sealbox via MCP : votre agent peut envoyer un secret, en demander un à quelqu’un et utiliser la réponse sans la lire.',
	introAgentCopy: 'Copier la configuration',
	introAgentLink: 'Comment le connecter',
	introAgentExample: 'Exemple d’un agent qui demande un mot de passe',
	introAgentAsk:
		'« Demande à Ana le mot de passe de la base de données et enregistre-le. »',
	introAgentStep1: 'Crée un lien pour Ana',
	introAgentStep2: 'Enregistre sa réponse dans un fichier',
	introAgentSees: 'Ce que voit votre agent',
	introAgentNav: 'L’utiliser depuis votre agent',
	introQ1: 'Et si quelqu’un ouvre le lien avant la bonne personne ?',
	introA1:
		'La première personne qui l’ouvre consomme une vue et, sur un lien à usage unique, le secret est supprimé dès qu’il est révélé. Envoyez le lien et la clé par des canaux différents pour que seul le destinataire puisse l’ouvrir.',
	introQ2: 'Puis-je le récupérer ?',
	introA2:
		'Non : le serveur ne garde que du contenu chiffré et n’a jamais la clé, donc un secret ouvert, expiré ou supprimé ne peut pas être récupéré. Créez un nouveau lien et envoyez-le à nouveau.',
	introQ3: 'À quoi sert le mot de passe ?',
	introA3:
		'Il est combiné à la clé dans votre navigateur, le lien seul n’ouvre donc pas le secret. Envoyez-le par un autre canal ; une mauvaise tentative compte seulement comme un échec et ne supprime pas le secret.',
	introQ4: 'Puis-je l’installer sur mon serveur ?',
	introA4Lead: 'Oui, c’est un logiciel libre qui s’exécute dans un conteneur.',
	introA4Link: 'L’installation et la configuration sont dans le README.',

	theme: 'Thème',
	themePresets: 'Couleur',
	themeTerminal: 'Terminal',
	themeLacre: 'Lacre',
	themeCiruela: 'Ciruela',
	themeBrand: 'Couleur de la marque',
	themeBlue: 'Bleu',
	themeTeal: 'Turquoise',
	themeAmber: 'Ambre',
	themeViolet: 'Violet',
	themeCustom: 'Couleur personnalisée',
	themeAppearance: 'Apparence',
	themeStyle: 'Style',
	themeNeutral: 'Neutre',
	themeMaterial: 'Material',
	themeLight: 'Clair',
	themeDark: 'Sombre',
	themeSystem: 'Système',
}
