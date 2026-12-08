// French. Typed against en, so a missing key is a type error.

import type { en } from './en'

export const fr: Record<keyof typeof en, string> = {
	appName: 'sealbox',
	footer: 'Chiffré dans votre navigateur',
	language: 'Langue',

	createTitle: 'Partagez un secret',
	createLead:
		'Le lien fonctionne le nombre de fois que vous choisissez, puis le secret est supprimé. Il est chiffré avant de quitter cette page.',
	secretLabel: 'Secret',
	secretPlaceholder: 'Collez un mot de passe, une clé, une note…',
	expiresLabel: 'Expire après',
	viewsLabel: 'Peut être ouvert',
	passwordLabel: 'Mot de passe',
	passwordOptional: 'facultatif',
	passwordHint:
		'Le destinataire en aura besoin aussi. Envoyez-le par un autre canal.',
	createButton: 'Créer le lien',
	shortcut: 'ou appuyez sur {keys}',
	creating: 'Chiffrement…',
	tooLong: 'Ce secret est trop long. La limite est de {n} caractères.',
	createFailed: 'Le secret n’a pas pu être créé. Réessayez dans un instant.',
	createRestricted:
		'Sur cette instance, la création de secrets est réservée au réseau de l’entreprise.',
	tooMany: 'Trop de requêtes. Réessayez dans {s} secondes.',
	attachLabel: 'Joindre des fichiers',
	attachButton: 'Ajouter des fichiers',
	attachDrop: 'Déposez les fichiers ici',
	attachHint: 'Jusqu’à {count} fichiers, {maxSize} chacun. Total {maxTotal}.',
	attachRemove: 'Retirer {name}',
	fileTooBig: '{name} est trop volumineux. La limite est de {size}.',
	fileTooMany: 'Trop de fichiers. La limite est de {count}.',
	totalTooBig: 'La taille totale dépasse la limite. Retirez quelques fichiers.',
	fileReadFailed: 'Le fichier n’a pas pu être lu. Réessayez.',
	uploadFailed: 'Les fichiers n’ont pas pu être envoyés. Rien n’a été partagé.',
	updating: 'Chiffrement des fichiers…',
	fileDone: '{name} : {done} sur {total}',
	uploadingFile: 'Envoi de {name}…',
	uploadDone: 'Envoyé',
	fileError: 'Un problème est survenu avec les fichiers.',
	filesRevealed: 'Vos fichiers',
	downloadFile: 'Télécharger {name}',
	downloading: 'Téléchargement…',
	downloadDone: 'Téléchargé',
	downloadFailed: 'Le téléchargement a échoué. Réessayez.',
	fileSaving: 'Enregistrement de {name}…',
	fileSaved: 'Enregistré',
	fileSaveFailed: '{name} n’a pas pu être enregistré.',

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
	readyOnce: 'une fois',
	readyTimes: '{n} fois',
	copy: 'Copier',
	copied: 'Copié',
	copyLink: 'Lien',
	splitTitle: 'Envoyez le lien et la clé séparément',
	splitLead:
		'Plus sûr : envoyez chacun par un canal différent, par exemple le lien par e-mail et la clé par messagerie.',
	linkNoKey: 'Lien sans clé',
	keyOnly: 'Clé',
	manageTitle: 'Gérer le lien',
	manageLead:
		'Conservez ce lien privé pour voir si le secret a été lu ou pour le supprimer. Il n’est affiché qu’une fois.',
	newSecret: 'Partager un autre secret',

	revealTitle: 'Quelqu’un vous a partagé un secret',
	revealLead:
		'Il peut être ouvert {views}. Une fois révélé, il peut disparaître pour de bon : copiez-le dans un endroit sûr.',
	revealOnceLeft: 'une fois de plus',
	revealTimesLeft: '{n} fois de plus',
	revealButton: 'Révéler le secret',
	tooLargeNoFSA:
		'Ces fichiers sont trop volumineux pour ce navigateur. Utilisez Chrome, Edge ou un autre navigateur Chromium sur ordinateur ou Android.',
	revealing: 'Déchiffrement…',
	passwordNeeded: 'Ce secret est protégé par un mot de passe.',
	passwordWrong:
		'Ce mot de passe n’a pas fonctionné. Vérifiez-le et réessayez.',
	keyNeeded: 'Saisissez la clé reçue séparément pour ouvrir ce secret.',
	keyLabel: 'Clé',
	keyPlaceholder: '43 caractères',
	keyContinue: 'Continuer',
	keyInvalid:
		'Cela ne ressemble pas à une clé sealbox. Elle comporte 43 caractères.',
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
	charsLeft: '{n} caractères restants',
	statePending: 'En cours de création',
	stateBurned: 'Supprimé',
	stateExpired: 'Expiré',
	viewsLeft: 'Ouvertures restantes',
	created: 'Créé',
	expires: 'Expire',
	firstOpened: 'Première ouverture',
	deletedAt: 'Supprimé',
	never: 'Pas encore',
	deleteNow: 'Supprimer le secret maintenant',
	deleteConfirm:
		'Le supprimer ? Le lien cessera de fonctionner pour tout le monde.',
	deleteYes: 'Oui, le supprimer',
	cancel: 'Annuler',
	deleted: 'Le secret a été supprimé.',
	manageGone: 'Ce lien de gestion n’est plus valide ou il est incomplet.',
	refresh: 'Actualiser',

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
		'Écrivez ci-dessous ce dont cette personne a besoin, avec des fichiers si elle en a demandé. Seule la personne qui a fait la demande peut l’ouvrir.',
	respondButton: 'Envoyer la réponse',
	respondFailed:
		'La réponse n’a pas pu être envoyée. Réessayez dans un instant.',
	keyMismatchTitle: 'Ce lien ne correspond pas à la demande',
	keyMismatchLead:
		'Quelque chose a modifié le lien en chemin. Rien n’a été envoyé. Ne l’utilisez pas : demandez un nouveau lien.',
	sentTitle: 'Envoyé',
	sentLead:
		'Seule la personne qui a fait la demande peut le lire. Il est supprimé après une ouverture.',
	tryAgain: 'Réessayer',
	openTitle: 'Quelqu’un a répondu à votre demande',
	openLead:
		'La réponse peut être ouverte une fois et elle est supprimée juste après.',
	openButton: 'Révéler la réponse',
	openGoneTitle: 'Cette réponse n’est pas disponible',
	openGoneLead:
		'Elle n’a peut-être pas encore de réponse, elle a déjà été ouverte ou la demande a expiré.',
	brokenTitle: 'Ce lien privé n’est pas valide',
	brokenLead:
		'La réponse ne s’ouvre qu’avec lui. Ouvrez exactement le lien privé que vous avez conservé en créant la demande.',
	answerTitle: 'Voici votre réponse',
	copyAnswer: 'Copier la réponse',
}
