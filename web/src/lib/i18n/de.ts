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
	genDone: 'Neuer Wert erzeugt.',
	codeView: 'Code-Ansicht',
	codeViewLabel: 'Geheimnis als Code mit Zeilennummern',
	expiresLabel: 'Läuft ab nach',
	viewsLabel: 'Kann geöffnet werden',
	passwordLabel: 'Passwort',
	passwordOptional: 'optional',
	passwordShow: 'Passwort anzeigen',
	passwordHide: 'Passwort ausblenden',
	strengthWeak: 'Schwach',
	strengthFair: 'Mittel',
	strengthGood: 'Gut',
	strengthStrong: 'Stark',
	passwordHint:
		'Die empfangende Person braucht es auch. Senden Sie es über einen anderen Weg.',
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
	attachLabel: 'Dateien anhängen',
	attachButton: 'Dateien hinzufügen',
	attachDrop: 'Dateien hier ablegen',
	attachHint: 'Bis zu {count} Dateien, je {maxSize}. Insgesamt {maxTotal}.',
	attachRemove: '{name} entfernen',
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
	readyOnce: 'einmal',
	readyTimes: '{n} Mal',
	copy: 'Kopieren',
	copied: 'Kopiert',
	copyLink: 'Link',
	splitTitle: 'Link und Schlüssel getrennt senden',
	splitLead:
		'Sicherer: Senden Sie beides über verschiedene Kanäle, zum Beispiel den Link per E-Mail und den Schlüssel per Chat.',
	linkNoKey: 'Link ohne Schlüssel',
	keyOnly: 'Schlüssel',
	manageTitle: 'Link verwalten',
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
	recentManageRow: 'Dieses Geheimnis verwalten, erstellt am {date}',
	recentRemove: 'Entfernen',
	recentRemoveRow: 'Dieses Geheimnis entfernen, erstellt am {date}',
	recentClearAll: 'Liste leeren',
	recentStatusFailed: 'Status nicht verfügbar',

	revealTitle: 'Jemand hat ein Geheimnis mit Ihnen geteilt',
	revealLead:
		'Jemand hat Ihnen über {name} ein Geheimnis geschickt. Es kann {views} geöffnet werden; jede Öffnung verbraucht einen Aufruf, also öffnen Sie es, wenn Sie bereit sind, es zu speichern.',
	revealOnceLeft: 'noch einmal',
	revealTimesLeft: 'noch {n} Mal',
	revealButton: 'Geheimnis aufdecken',
	tooLargeNoFSA:
		'Diese Dateien sind zu groß für diesen Browser. Verwenden Sie Chrome, Edge oder einen anderen Chromium-Browser auf dem Desktop oder unter Android.',
	revealing: 'Wird entschlüsselt …',
	passwordNeeded: 'Dieses Geheimnis ist mit einem Passwort geschützt.',
	passwordWrong:
		'Dieses Passwort war falsch. Prüfen Sie es und versuchen Sie es noch einmal.',
	keyNeeded:
		'Geben Sie den separat erhaltenen Schlüssel ein. Haben Sie einen einzigen vollständigen Link über {name} erhalten, öffnen Sie ihn erneut aus Ihrer Nachricht.',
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
	cancel: 'Abbrechen',
	holdToDelete: 'Zum Löschen gedrückt halten',
	holdHint: 'Leertaste oder Eingabe gedrückt halten.',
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
		'{name} hat Sie um ein Geheimnis gebeten. Beim Senden wird es in diesem Browser verschlüsselt, und nur die anfragende Person kann es öffnen.',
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
		'Ein früherer Versuch hält diese Anforderung noch. Warten Sie 15 Minuten und versuchen Sie es erneut.',
	keyMismatchTitle: 'Dieser Link passt nicht zur Anforderung',
	keyMismatchLead:
		'Unterwegs wurde der Link verändert. Es wurde nichts gesendet. Verwenden Sie ihn nicht: Bitten Sie um einen neuen Link.',
	sentTitle: 'Gesendet',
	sentLead:
		'Nur die anfragende Person kann es lesen. Es wird nach dem ersten Öffnen gelöscht.',
	actionFailed: 'Fehler',
	tryAgain: 'Erneut versuchen',
	openTitle: 'Jemand hat auf Ihre Anforderung geantwortet',
	openLead:
		'Die Antwort lässt sich einmal öffnen und wird direkt danach gelöscht.',
	openButton: 'Antwort aufdecken',
	openGoneTitle: 'Diese Antwort ist nicht verfügbar',
	openGoneLead:
		'Vielleicht wurde noch nicht geantwortet, sie wurde schon geöffnet, oder die Anforderung ist abgelaufen.',
	brokenTitle: 'Dieser private Link ist nicht gültig',
	brokenLead:
		'Die Antwort lässt sich nur damit öffnen. Öffnen Sie genau den privaten Link, den Sie beim Erstellen der Anforderung aufbewahrt haben.',
	answerTitle: 'Hier ist Ihre Antwort',
	copyAnswer: 'Antwort kopieren',
	introHowTitle: 'So funktioniert es',
	introStep1:
		'Einfügen. Der Inhalt wird in diesem Browser verschlüsselt, bevor er ihn verlässt.',
	introStep2:
		'Link senden. Der Schlüssel steht im Link, der Server bekommt ihn also nie.',
	introStep3:
		'Öffnen und löschen. Oder ablaufen, je nachdem, was zuerst kommt.',
	introServerTitle: 'Was der Server sehen kann',
	introStoresTitle: 'Er speichert',
	introStore1: 'Den verschlüsselten Inhalt und seine ungefähre Größe.',
	introStore2:
		'Wann das Geheimnis erstellt, geöffnet und gelöscht wurde und wie viele Aufrufe und Dateien es hat.',
	introStore3:
		'Ihre Netzwerkadresse in den Zählern für die Anfragebegrenzung und im Prüfprotokoll, wenn der Betrieb die Adressprotokollierung einschaltet.',
	introNeverTitle: 'Er bekommt nie',
	introNever1: 'Den Inhalt und den Schlüssel.',
	introNever2: 'Das Passwort.',
	introNever3: 'Dateinamen und Dateitypen.',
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
	introQ5: 'Können meine Agenten es nutzen?',
	introA5Lead:
		'Ja, der Befehlszeilen-Client enthält einen MCP-Server zum Teilen von Geheimnissen und zum Prüfen ihres Status.',
	introA5Link:
		'Das Lesen von Geheimnisinhalten braucht eine ausdrückliche Option; die Nutzung steht im README.',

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
