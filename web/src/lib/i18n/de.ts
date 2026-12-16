// German (formal address). Typed against en, so a missing key is a type error.

import type { en } from './en'

export const de: Record<keyof typeof en, string> = {
	footer: 'In Ihrem Browser verschlüsselt',
	language: 'Sprache',
	skipToContent: 'Zum Hauptinhalt springen',
	headerNav: 'Site',
	leaveConfirm:
		'Diese Seite verlassen? Ihr Inhalt ist nirgendwo sonst gespeichert und geht verloren.',

	createTitle: 'Geheimnis teilen',
	createLead:
		'Der Link funktioniert so oft, wie Sie es wählen, danach wird das Geheimnis gelöscht. Es wird verschlüsselt, bevor es diese Seite verlässt.',
	secretLabel: 'Geheimnis',
	secretPlaceholder: 'Passwort, Schlüssel oder Notiz einfügen …',
	genKind: 'Werttyp',
	genKindPassword: 'Zufälliges Passwort',
	genKindPassphrase: 'Passphrase',
	genKindKey: 'API-Schlüssel',
	genGenerate: 'Erzeugen',
	genLength: 'Länge',
	genSymbols: 'Sonderzeichen',
	genWords: 'Wörter',
	genSeparator: 'Trennzeichen',
	genSepDash: 'Bindestrich',
	genSepSpace: 'Leerzeichen',
	genSepDot: 'Punkt',
	genSepUnderscore: 'Unterstrich',
	genFormat: 'Format',
	genFormatBase64: 'Base64url',
	genFormatHex: 'Hex',
	genRange: 'Von {min} bis {max}.',
	genLengthAdjusted: 'Länge auf {n} angepasst.',
	genWordsAdjusted: 'Wortzahl auf {n} angepasst.',
	genDone: 'Neuer Wert erzeugt.',
	genUndone: 'Der vorherige Text wurde wiederhergestellt.',
	codeView: 'Code-Ansicht',
	codeViewLabel: 'Geheimnis als Code mit Zeilennummern',
	secretBoxLabel: 'Geheimnistext',
	answerBoxLabel: 'Antworttext',
	expiresLabel: 'Läuft ab nach',
	viewsLabel: 'Kann geöffnet werden',
	passwordLabel: 'Passwort',
	passwordOptional: 'optional',
	passwordMandatory: 'erforderlich',
	passwordShow: 'Passwort anzeigen',
	passwordHide: 'Passwort ausblenden',
	strengthWeak: 'Schwach',
	strengthFair: 'Mittel',
	strengthGood: 'Gut',
	strengthStrong: 'Stark',
	passwordRequired:
		'Geben Sie ein Passwort ein oder schalten Sie den Passwortschalter aus, um den Link zu erstellen.',
	passwordHint:
		'Sie wird zum Erstellen des Links benötigt und die empfangende Person braucht sie auch. Senden Sie sie über einen anderen Weg.',
	createButton: 'Link erstellen',
	shortcut: 'oder {keys} drücken',
	creating: 'Verschlüsseln …',
	tooLong: 'Dieses Geheimnis ist zu lang. Entfernen Sie etwa {n} Zeichen.',
	createFailed:
		'Das Geheimnis konnte nicht erstellt werden. Versuchen Sie es gleich noch einmal.',
	createCancelled: 'Hochladen abgebrochen. Es wurde nichts geteilt.',
	backendDown:
		'Der Dienst konnte gerade nicht antworten. Versuchen Sie es gleich noch einmal.',
	networkDown:
		'Keine Antwort vom Server. Prüfen Sie die Verbindung und versuchen Sie es erneut.',
	readLost:
		'Die Verbindung brach ab, bevor die Antwort ankam. Dieser Versuch hat womöglich einen Aufruf verbraucht. Prüfen Sie die Verbindung und versuchen Sie es erneut.',
	createRestricted:
		'Auf dieser Instanz können Geheimnisse nur aus dem Firmennetz erstellt werden.',
	tooMany: 'Zu viele Anfragen. Versuchen Sie es in {s} Sekunden noch einmal.',
	tooManyMinute:
		'Zu viele Anfragen. Versuchen Sie es in etwa 1 Minute noch einmal.',
	tooManyMinutes:
		'Zu viele Anfragen. Versuchen Sie es in etwa {n} Minuten noch einmal.',
	attachLabel: 'Dateien anhängen',
	attachButton: 'Dateien hinzufügen',
	attachDrop: 'Dateien hier ablegen',
	attachHint: 'Bis zu {count} Dateien, je {maxSize}. Insgesamt {maxTotal}.',
	attachRemove: '{name} entfernen',
	attachCountZero: 'Keine Dateien angehängt.',
	attachCountOne: '1 Datei angehängt.',
	attachCountMany: '{n} Dateien angehängt.',
	fileTooBig: '{name} ist zu groß. Das Limit liegt bei {size}.',
	fileTooMany: 'Zu viele Dateien. Das Limit liegt bei {count}.',
	totalTooBig:
		'Die Gesamtgröße überschreitet das Limit. Entfernen Sie einige Dateien.',
	fileDone: '{name}: {done} von {total}',
	uploadProgress: 'Hochladefortschritt',
	uploadingFile: '{name} wird hochgeladen …',
	finishing: 'Wird abgeschlossen …',
	filesRevealed: 'Ihre Dateien',
	download: 'Herunterladen',
	downloadFile: '{name} herunterladen',
	downloading: 'Wird heruntergeladen …',
	downloadDone: 'Heruntergeladen',

	hour: '1 Stunde',
	hours: '{n} Stunden',
	day: '1 Tag',
	days: '{n} Tage',
	week: '1 Woche',
	once: '1 Mal',
	times: '{n} Mal',

	readyTitle: 'Ihr Link ist bereit',
	readyLead:
		'Jede Person mit diesem Link kann das Geheimnis {views} öffnen. Es läuft {when} ab.',
	readyLeadPassword:
		'Wer diesen Link und das Passwort hat, kann das Geheimnis {views} öffnen. Es läuft {when} ab.',
	readyPasswordHint:
		'Senden Sie das Passwort über einen anderen Weg; hier wird es nicht mehr angezeigt.',
	readyOnce: 'einmal',
	readyTimes: '{n} Mal',
	copy: 'Kopieren',
	copied: 'Kopiert',
	copyFailed: '{key}+C drücken zum Kopieren',
	copyFailedTouch: 'Markierten Text kopieren',
	copyLink: 'Link zum Senden',
	splitTitle: 'Link und Schlüssel getrennt senden',
	splitLead:
		'Sicherer: Senden Sie beides über verschiedene Kanäle, zum Beispiel den Link per E-Mail und den Schlüssel per Chat.',
	linkNoKey: 'Link ohne Schlüssel',
	keyOnly: 'Schlüssel',
	manageTitle: 'Verwaltungslink',
	manageLead:
		'Bewahren Sie diesen privaten Link auf, um zu sehen, ob das Geheimnis gelesen wurde, oder um es zu löschen. Er wird nur einmal angezeigt.',
	newSecret: 'Weiteres Geheimnis teilen',
	// Den Link weitergeben: der QR-Code für ein Telefon, das Mailto für ein Postfach.
	showQr: 'QR-Code zeigen',
	qrAlt: 'QR-Code des Links',
	qrHint:
		'Der Code enthält den ganzen Link samt Schlüssel: mit der Kamera eines Telefons darauf halten, und das Geheimnis öffnet sich dort.',
	shareByEmail: 'Per E-Mail senden',
	emailSubject: 'Ein Geheimnis für Sie',
	emailIntro:
		'Ich habe ein Geheimnis mit Ihnen geteilt. Öffnen Sie diesen Link, um es zu lesen:',
	emailNote: 'Der Link funktioniert so oft, wie ich es gewählt habe.',
	emailPasswordNote:
		'Es fragt nach einem Passwort, das ich Ihnen separat schicke.',
	emailHint:
		'Ihr E-Mail-Anbieter sieht diesen Link. Senden Sie bei einem heiklen Geheimnis Link und Schlüssel getrennt.',
	rememberLabel: 'Auf diesem Gerät merken',
	rememberHint:
		'Fügt den Verwaltungslink diesem Browser hinzu. Der Link selbst und der Schlüssel werden nie gespeichert.',

	// Letzte Links auf diesem Gerät (optional, nur Verwaltungslinks).
	recentLink: 'Zuletzt',
	recentTitle: 'Letzte Links auf diesem Gerät',
	recentLead:
		'Die in diesem Browser gespeicherten Verwaltungslinks mit ihrem aktuellen Status.',
	recentNote:
		'Jede Person, die diesen Browser benutzt, sieht diese Links und kann ihre Verwaltungsseite öffnen: Sie zeigt, ob ein Geheimnis gelesen wurde, und kann es löschen. Das Geheimnis selbst öffnet sie nie.',
	recentEmpty: 'Auf diesem Gerät sind noch keine Links gespeichert.',
	recentManage: 'Verwalten',
	recentManageRow: 'Link {n} verwalten, erstellt am {date}',
	recentRemove: 'Entfernen',
	recentRemoveRow: 'Link {n} entfernen, erstellt am {date}',
	recentClearAll: 'Liste leeren',
	undo: 'Rückgängig',
	recentRemoved: 'Der Link wurde entfernt.',
	recentCleared: 'Die Liste wurde geleert.',
	recentRestored: 'Die Liste wurde wiederhergestellt.',
	recentStatusFailed: 'Status nicht verfügbar',

	revealTitle: 'Jemand hat ein Geheimnis mit Ihnen geteilt',
	revealLead:
		'Jemand hat Ihnen über {name} ein Geheimnis geschickt. Es kann {views} geöffnet werden; jede Öffnung verbraucht einen Aufruf, also öffnen Sie es, wenn Sie bereit sind, es zu speichern.',
	revealOnceLeft: 'nur einmal',
	revealTimesLeft: 'noch {n} Mal',
	filesNoticeOne: 'Enthält 1 Datei, insgesamt etwa {size}.',
	filesNotice: 'Enthält {n} Dateien, insgesamt etwa {size}.',
	filesDownloadBefore:
		'Dateien können 10 Minuten nach dem Aufdecken des Geheimnisses heruntergeladen werden, oder bis es am {when} abläuft.',
	answerFilesDownloadBefore:
		'Enthält die Antwort Dateien, können sie 10 Minuten nach dem Öffnen heruntergeladen werden.',
	filesDownloadUntil:
		'Dateien können bis {when} heruntergeladen werden (10 Minuten nach dem Aufdecken).',
	filesDownloadSoon:
		'Dateien können noch 1 Minute lang heruntergeladen werden.',
	filesDownloadEnding:
		'Dateien können noch weniger als eine Minute lang heruntergeladen werden.',
	filesDownloadOver:
		'Die Downloadzeit ist abgelaufen. Dateien können nur innerhalb von 10 Minuten nach dem Aufdecken des Geheimnisses heruntergeladen werden.',
	answerFilesDownloadOver:
		'Die Downloadzeit ist abgelaufen. Dateien können nur innerhalb von 10 Minuten nach dem Öffnen der Antwort heruntergeladen werden.',
	revealButton: 'Geheimnis aufdecken',
	tooLargeNoFSA:
		'Diese Dateien sind zu groß für diesen Browser. Verwenden Sie Chrome, Edge oder einen anderen Chromium-Browser auf dem Desktop oder unter Android.',
	revealing: 'Wird entschlüsselt …',
	passwordNeeded: 'Dieses Geheimnis ist mit einem Passwort geschützt.',
	passwordWrong:
		'Dieses Passwort war falsch. Prüfen Sie es und versuchen Sie es noch einmal.',
	keyNeeded:
		'Geben Sie den separat erhaltenen Schlüssel ein. Haben Sie einen einzigen vollständigen Link erhalten, öffnen Sie ihn erneut aus Ihrer Nachricht.',
	reopenTitle: 'Öffnen Sie den Link erneut',
	reopenLead:
		'Diese Seite hat den Schlüssel aus dem Link nicht mehr. Öffnen Sie den ursprünglichen Link erneut aus Ihrer Nachricht.',
	reopenPrivateLead:
		'Diese Seite hat den Schlüssel aus dem Link nicht mehr. Öffnen Sie ihn erneut von dort, wo Sie ihn aufbewahrt haben.',
	keyLabel: 'Schlüssel',
	keyPlaceholder: '43 Zeichen',
	keyContinue: 'Weiter',
	keyInvalid:
		'Das sieht nicht nach einem sealbox-Schlüssel aus. Er hat 43 Zeichen.',
	keyOtherSecret:
		'Dieser Link gehört zu einem anderen Geheimnis. Fügen Sie nur den Schlüssel für diesen Link ein oder öffnen Sie den anderen Link.',
	secretRevealed: 'Hier ist Ihr Geheimnis',
	revealedGone:
		'Das war die letzte Öffnung: Das Geheimnis wurde vom Server gelöscht.',
	revealedLeftOne: 'Es kann noch einmal geöffnet werden, bis es abläuft.',
	revealedLeft: 'Es kann noch {n} Mal geöffnet werden, bis es abläuft.',
	copySecret: 'Geheimnis kopieren',
	goneTitle: 'Dieses Geheimnis ist nicht verfügbar',
	goneLead:
		'Vielleicht wurde es bereits geöffnet, ist abgelaufen oder gelöscht worden, oder der Link ist unvollständig. Bitten Sie die absendende Person um einen neuen.',
	checking: 'Link wird geprüft …',
	notFoundTitle: 'Seite nicht gefunden',
	notFoundLead:
		'Unter dieser Adresse gibt es keine Seite. Prüfen Sie den Link oder kehren Sie zur Startseite zurück.',
	homeLink: 'Zur Startseite',

	signInTitle: 'Anmelden, um ein Geheimnis zu erstellen',
	signInLead:
		'Melden Sie sich mit Ihrem Firmenkonto an, um ein Geheimnis zu erstellen. Zum Öffnen eines Geheimnisses ist nie ein Konto nötig.',
	signInButton: 'Anmelden',
	signInGitHub: 'Mit GitHub anmelden',
	signOut: 'Abmelden',
	sessionExpired:
		'Ihre Sitzung ist abgelaufen. Melden Sie sich erneut an, um das Geheimnis zu erstellen.',
	manageHeading: 'Status des Geheimnisses',
	stateReady: 'Noch nicht geöffnet',
	stateRead: 'Geöffnet',
	stateReadGone: 'Geöffnet · vom Server gelöscht',
	stateOpenedView: 'Geöffnet · noch 1 Aufruf',
	stateOpenedViews: 'Geöffnet · noch {n} Aufrufe',
	charsLeft: 'Noch etwa {n} Zeichen',
	statePending: 'Wird erstellt',
	stateBurned: 'Gelöscht',
	stateExpired: 'Abgelaufen',
	viewsLeft: 'Verbleibende Öffnungen',
	created: 'Erstellt',
	expires: 'Läuft ab',
	firstOpened: 'Zuerst geöffnet',
	deletedAt: 'Gelöscht',
	never: 'Noch nicht',
	deleteNow: 'Geheimnis jetzt löschen',
	deleteConfirm:
		'Wirklich löschen? Der Link funktioniert dann für niemanden mehr.',
	deleteFailed:
		'Das Geheimnis konnte nicht gelöscht werden. Versuchen Sie es gleich noch einmal.',
	deleteUnknown:
		'Der Server hat nicht geantwortet, das Geheimnis ist vielleicht schon gelöscht. Versuchen Sie es noch einmal, um sicherzugehen.',
	cancel: 'Abbrechen',
	holdToDelete: 'Zum Löschen gedrückt halten',
	holdHint: 'Leertaste oder Eingabe halten oder zweimal drücken.',
	pressAgainToDelete: 'Zum Löschen erneut drücken',
	deleting: 'Wird gelöscht…',
	deleted: 'Das Geheimnis wurde gelöscht.',
	titleDeleted: 'Geheimnis gelöscht',
	deletedLead:
		'Das Geheimnis ist vom Server entfernt, deshalb funktioniert keiner der beiden Links mehr. Sie können jetzt ein weiteres Geheimnis teilen.',
	manageGone:
		'Dieser Verwaltungslink ist nicht mehr gültig oder unvollständig.',
	refresh: 'Aktualisieren',
	refreshSaved: 'Aktualisiert',
	refreshFailed: 'Aktualisieren fehlgeschlagen',

	requestInstead: 'Stattdessen ein Geheimnis anfordern',
	shareInstead: 'Stattdessen ein Geheimnis teilen',
	requestTitle: 'Geheimnis anfordern',
	requestLead:
		'Sie erhalten einen Link für die Person, die das Geheimnis hat. Die Antwort kommt einmal zurück und lässt sich nur mit einem privaten Link öffnen, den Sie aufbewahren.',
	createRequestButton: 'Anforderung erstellen',
	requestTtlTitle: 'Wie lange soll die Anforderung offen bleiben?',
	requestTtlLead: 'Nach dieser Zeit kann niemand mehr antworten.',
	requestTtlButton: 'Links erstellen',
	requestFailed:
		'Die Anforderung konnte nicht erstellt werden. Versuchen Sie es gleich noch einmal.',
	limitsFailed:
		'Die Grenzen konnten nicht geladen werden. Prüfen Sie die Verbindung und versuchen Sie es erneut.',
	requestReadyTitle: 'Ihre Links für die Anforderung sind bereit',
	requestReadyLead:
		'Zwei Links: den öffentlichen zum Senden, den privaten zum Aufbewahren.',
	copyPublicLink: 'Öffentlicher Link',
	publicLinkLead:
		'Senden Sie diesen Link an die Person, die das Geheimnis hat. Wer ihn hat, kann Ihnen einmal antworten.',
	copyPrivateLink: 'Privater Link',
	privateLinkLead:
		'Nur mit diesem Link lässt sich die Antwort später öffnen, und er wird nirgends gespeichert. Bewahren Sie ihn sicher auf.',
	respondTitle: 'Jemand hat Sie um ein Geheimnis gebeten',
	respondLead:
		'Jemand hat Sie über {name} um ein Geheimnis gebeten. Was Sie senden, Text oder Dateien, wird in diesem Browser verschlüsselt, und nur diese Person kann es öffnen.',
	respondButton: 'Antwort senden',
	respondFailed:
		'Die Antwort konnte nicht gesendet werden. Versuchen Sie es gleich noch einmal.',
	respondGoneTitle: 'Diese Anforderung ist nicht verfügbar',
	respondGoneLead:
		'Vielleicht wurde sie bereits beantwortet, ist abgelaufen, oder der Link ist unvollständig. Bitten Sie die absendende Person um einen neuen.',
	respondLocked:
		'Das Senden hat begonnen, die Antwort lässt sich jetzt nicht mehr ändern. Versuchen Sie es erneut, um es abzuschließen.',
	respondMaybeSent:
		'Ihre Antwort ist vielleicht schon angekommen. Fragen Sie die anfragende Person, bevor Sie sie noch einmal senden.',
	respondHeld:
		'Ein früherer Versuch hält diese Anforderung noch. Warten Sie 2 Minuten und versuchen Sie es erneut.',
	keyMismatchTitle: 'Dieser Link passt nicht zur Anforderung',
	keyMismatchLead:
		'Unterwegs wurde der Link verändert. Es wurde nichts gesendet. Verwenden Sie ihn nicht: Bitten Sie um einen neuen Link.',
	sentTitle: 'Gesendet',
	sentLead:
		'Nur die anfragende Person kann es lesen. Es wird nach dem ersten Öffnen gelöscht.',
	actionFailed: 'Fehler',
	tryAgain: 'Erneut versuchen',
	openTitle: 'Die Antwort auf Ihre Anforderung öffnen',
	openLead:
		'Falls geantwortet wurde, können Sie sie einmal öffnen; danach wird sie sofort gelöscht.',
	openButton: 'Antwort öffnen',
	openGoneTitle: 'Diese Antwort ist nicht verfügbar',
	openGoneLead:
		'Vielleicht wurde noch nicht geantwortet. Vielleicht wurde sie auch schon geöffnet oder die Anforderung ist abgelaufen. Sie können diesen privaten Link später erneut öffnen, um nachzusehen.',
	checkAgain: 'Erneut prüfen',
	brokenTitle: 'Dieser private Link ist nicht gültig',
	brokenLead:
		'Die Antwort lässt sich nur damit öffnen. Öffnen Sie genau den privaten Link, den Sie beim Erstellen der Anforderung aufbewahrt haben.',
	answerTitle: 'Hier ist Ihre Antwort',
	answerGone:
		'Das war die einzige Öffnung: Die Antwort wurde vom Server gelöscht.',
	copyAnswer: 'Antwort kopieren',
	introWhoTitle: 'Wer sieht was',
	introSample: 'Hallo, Welt',
	introYou: 'Sie',
	introYouText:
		'Sie fügen das Geheimnis ein. Es wird in diesem Browser verschlüsselt, bevor es ihn verlässt.',
	introServer: 'Der Server',
	introServerText:
		'Er speichert den verschlüsselten Text, seine ungefähre Größe, die Zeitpunkte und Ihre IP-Adresse, um Missbrauch zu begrenzen. Nie den Schlüssel, das Passwort oder die Dateinamen.',
	introReader: 'Wer es empfängt',
	introReaderText:
		'Öffnet den Link, der den Schlüssel enthält. Danach wird es gelöscht, oder früher, wenn es abläuft.',
	introAgentTitle: 'Oder Ihr Agent übernimmt es',
	introAgentText:
		'Verbinden Sie sealbox über MCP: Ihr Agent kann ein Geheimnis senden, jemanden um eines bitten und die Antwort verwenden, ohne sie zu lesen.',
	introAgentCopy: 'Konfiguration kopieren',
	introAgentLink: 'So verbinden Sie ihn',
	introAgentExample: 'Beispiel: Ein Agent bittet um ein Passwort',
	introAgentAsk: '„Bitte Ana um das Datenbankpasswort und speichere es.“',
	introAgentStep1: 'Erstellt einen Link für Ana',
	introAgentStep2: 'Speichert ihre Antwort in einer Datei',
	introAgentSees: 'Das sieht Ihr Agent',
	introAgentNav: 'Mit Ihrem Agenten verwenden',
	introQ1: 'Was, wenn jemand den Link vor der richtigen Person öffnet?',
	introA1:
		'Wer ihn zuerst öffnet, verbraucht einen Aufruf, und bei einem Einmal-Link wird das Geheimnis gelöscht, sobald es aufgedeckt ist. Senden Sie Link und Schlüssel über verschiedene Wege, damit nur die Empfängerin ihn öffnen kann.',
	introQ2: 'Kann ich es zurückholen?',
	introA2:
		'Nein: Der Server speichert nur verschlüsselten Inhalt und hat den Schlüssel nie, ein geöffnetes, abgelaufenes oder gelöschtes Geheimnis lässt sich also nicht wiederherstellen. Erstellen Sie einen neuen Link und senden Sie ihn erneut.',
	introQ3: 'Wozu dient das Passwort?',
	introA3:
		'Es wird in Ihrem Browser mit dem Schlüssel verbunden, der Link allein öffnet das Geheimnis also nicht. Senden Sie es über einen anderen Weg; ein falscher Versuch zählt nur als Fehlversuch und löscht das Geheimnis nicht.',
	introQ4: 'Kann ich es selbst installieren?',
	introA4Lead: 'Ja, es ist quelloffen und läuft in einem Container.',
	introA4Link: 'Einrichtung und Konfiguration stehen im README.',

	theme: 'Design',
	themePresets: 'Farbe',
	themeTerminal: 'Terminal',
	themeLacre: 'Lacre',
	themeCiruela: 'Ciruela',
	themeBrand: 'Markenfarbe',
	themeBlue: 'Blau',
	themeTeal: 'Türkis',
	themeAmber: 'Bernstein',
	themeViolet: 'Violett',
	themeCustom: 'Eigene Farbe',
	themeAppearance: 'Erscheinungsbild',
	themeStyle: 'Stil',
	themeNeutral: 'Neutral',
	themeMaterial: 'Material',
	themeLight: 'Hell',
	themeDark: 'Dunkel',
	themeSystem: 'System',
}
