// English strings: the source of truth for keys, placeholders and meaning.
// Every other dictionary is typed against this one.

export const en = {
	footer: 'Encrypted in your browser',
	language: 'Language',
	skipToContent: 'Skip to main content',
	headerNav: 'Site',
	leaveConfirm:
		'Leave this page? What it holds is not saved anywhere else and will be lost.',

	createTitle: 'Share a secret',
	createLead:
		'The link works for the number of views you choose, then the secret is deleted. It is encrypted before it leaves this page.',
	secretLabel: 'Secret',
	secretPlaceholder: 'Paste a password, a key, a note…',
	genKind: 'Value type',
	genKindPassword: 'Random password',
	genKindPassphrase: 'Passphrase',
	genKindKey: 'API key',
	genGenerate: 'Generate',
	genLength: 'Length',
	genSymbols: 'Symbols',
	genWords: 'Words',
	genSeparator: 'Separator',
	genSepDash: 'Dash',
	genSepSpace: 'Space',
	genSepDot: 'Dot',
	genSepUnderscore: 'Underscore',
	genFormat: 'Format',
	genFormatBase64: 'Base64url',
	genFormatHex: 'Hex',
	genRange: 'From {min} to {max}.',
	genLengthAdjusted: 'Length adjusted to {n}.',
	genWordsAdjusted: 'Word count adjusted to {n}.',
	genDone: 'New value generated.',
	genUndone: 'Previous text restored.',
	codeView: 'Code view',
	codeViewLabel: 'Secret as code with line numbers',
	secretBoxLabel: 'Secret text',
	answerBoxLabel: 'Answer text',
	expiresLabel: 'Expires after',
	viewsLabel: 'Can be opened',
	passwordLabel: 'Password',
	passwordOptional: 'optional',
	passwordMandatory: 'required',
	passwordShow: 'Show password',
	passwordHide: 'Hide password',
	strengthWeak: 'Weak',
	strengthFair: 'Fair',
	strengthGood: 'Good',
	strengthStrong: 'Strong',
	passwordRequired:
		'Enter a password, or turn the password switch off, to create the link.',
	passwordHint:
		'You need it to create the link, and the recipient will need it too. Send it another way.',
	createButton: 'Create link',
	shortcut: 'or press {keys}',
	creating: 'Encrypting…',
	tooLong: 'This secret is too long. Remove about {n} characters.',
	createFailed: 'The secret could not be created. Try again in a moment.',
	createCancelled: 'Upload cancelled. Nothing was shared.',
	backendDown: 'The service could not answer right now. Try again in a moment.',
	networkDown:
		'No answer from the server. Check your connection and try again.',
	readLost:
		'The connection dropped before the answer arrived. This try may have used a view. Check your connection and try again.',
	createRestricted:
		'Creating secrets is restricted to the company network on this instance.',
	tooMany: 'Too many requests. Try again in {s} seconds.',
	tooManyMinute: 'Too many requests. Try again in about 1 minute.',
	tooManyMinutes: 'Too many requests. Try again in about {n} minutes.',
	attachLabel: 'Attach files',
	attachButton: 'Add files',
	attachDrop: 'Drop files here',
	attachHint: 'Up to {count} files, {maxSize} each. Total {maxTotal}.',
	attachRemove: 'Remove {name}',
	attachCountZero: 'No files attached.',
	attachCountOne: '1 file attached.',
	attachCountMany: '{n} files attached.',
	fileTooBig: '{name} is too large. The limit is {size}.',
	fileTooMany: 'Too many files. The limit is {count}.',
	totalTooBig: 'The total size is over the limit. Remove some files.',
	fileDone: '{name}: {done} of {total}',
	uploadingFile: 'Uploading {name}…',
	finishing: 'Finishing…',
	uploadProgress: 'Upload progress',
	filesRevealed: 'Your files',
	download: 'Download',
	downloadFile: 'Download {name}',
	downloading: 'Downloading…',
	downloadDone: 'Downloaded',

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
	readyLeadPassword:
		'Whoever has this link and the password can open the secret {views}. It expires {when}.',
	readyPasswordHint:
		'Send the password another way; it is not shown here anymore.',
	readyOnce: 'once',
	readyTimes: '{n} times',
	copy: 'Copy',
	copied: 'Copied',
	copyFailed: 'Press {key}+C to copy',
	copyFailedTouch: 'Copy the selected text',
	copyLink: 'Link to send',
	splitTitle: 'Send the link and the key separately',
	splitLead:
		'Safer: send each through a different channel, for example the link by email and the key by chat.',
	linkNoKey: 'Link without key',
	keyOnly: 'Key',
	manageTitle: 'Private link for you',
	manageLead:
		'Keep this private link to see whether the secret was read or to delete it. It is shown only once.',
	newSecret: 'Share another secret',
	// Handing the link over: the QR code for a phone, the mailto for an inbox.
	showQr: 'Show QR',
	qrAlt: 'QR code for the link',
	qrHint:
		'The code carries the whole link, key included: point a phone camera at it and the secret opens there.',
	shareByEmail: 'Send by email',
	emailSubject: 'A secret for you',
	emailIntro: 'I shared a secret with you. Open this link to read it:',
	emailNote: 'The link works for the number of views I chose.',
	emailPasswordNote:
		'It will ask for a password, which I am sending you separately.',
	emailHint:
		'Your email provider sees this link. For a sensitive secret, send the link and the key separately.',
	rememberLabel: 'Remember on this device',
	rememberHint:
		'Adds the manage link to this browser. The link itself and the key are never stored.',

	// Recent links on this device (opt-in, manage links only).
	recentLink: 'Recent',
	recentTitle: 'Recent links on this device',
	recentLead: 'The manage links saved in this browser, with their live status.',
	recentNote:
		'Anyone who uses this browser can see these links and open their manage page: it shows whether a secret was read and can delete it. It never opens the secret.',
	recentEmpty: 'No links saved on this device yet.',
	recentManage: 'Manage',
	recentManageRow: 'Manage link {n}, created {date}',
	recentRemove: 'Remove',
	recentRemoveRow: 'Remove link {n}, created {date}',
	recentClearAll: 'Clear the list',
	undo: 'Undo',
	recentRemoved: 'The link was removed.',
	recentCleared: 'The list was cleared.',
	recentRestored: 'The list was restored.',
	recentStatusFailed: 'Status unavailable',

	revealTitle: 'Someone shared a secret with you',
	revealLead:
		'Someone sent you a secret through {name}. It can be opened {views}; opening it uses one view, so do it when you are ready to save it.',
	revealOnceLeft: 'once',
	revealTimesLeft: '{n} more times',
	filesNoticeOne: 'Includes 1 file, about {size} in total.',
	filesNotice: 'Includes {n} files, about {size} in total.',
	filesDownloadBefore:
		'Files can be downloaded for 10 minutes after you reveal the secret, or until it expires on {when}.',
	answerFilesDownloadBefore:
		'If the answer includes files, they can be downloaded for 10 minutes after you open it.',
	filesDownloadUntil:
		'Files can be downloaded until {when} (10 minutes after reveal).',
	filesDownloadSoon: 'Files can be downloaded for 1 more minute.',
	filesDownloadEnding: 'Files can be downloaded for less than a minute.',
	filesDownloadOver:
		'The download time is over. Files can only be downloaded within 10 minutes of revealing the secret.',
	answerFilesDownloadOver:
		'The download time is over. Files can only be downloaded within 10 minutes of opening the answer.',
	revealButton: 'Reveal secret',
	tooLargeNoFSA:
		'These files are too large for this browser to open. Use Chrome, Edge or another Chromium browser on desktop or Android.',
	revealing: 'Decrypting…',
	passwordNeeded: 'This secret is protected with a password.',
	passwordWrong: 'That password did not work. Check it and try again.',
	keyNeeded:
		'Enter the key you received separately. If you were sent one complete link, open it again from your message.',
	reopenTitle: 'Open the link again',
	reopenLead:
		'This page no longer has the key that came with the link. Open the original link again from your message.',
	reopenPrivateLead:
		'This page no longer has the key that came with the link. Open it again from where you saved it.',
	keyLabel: 'Key',
	keyPlaceholder: '43 characters',
	keyContinue: 'Continue',
	keyInvalid: 'That does not look like a sealbox key. It has 43 characters.',
	keyOtherSecret:
		'That link is for another secret. Paste only the key for this link, or open the other link.',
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
	notFoundTitle: 'Page not found',
	notFoundLead:
		'There is no page at this address. Check the link, or go back to the home page.',
	homeLink: 'Go to the home page',

	// Login UI
	signInTitle: 'Sign in to create a secret',
	signInLead:
		'Sign in with your company account to create a secret. Opening a secret never needs an account.',
	signInButton: 'Sign in',
	signInGitHub: 'Sign in with GitHub',
	signOut: 'Sign out',
	sessionExpired: 'Your session expired. Sign in again to create the secret.',
	manageHeading: 'Secret status',
	stateReady: 'Not opened yet',
	stateRead: 'Opened',
	stateReadGone: 'Opened · deleted from the server',
	stateOpenedView: 'Opened · 1 view left',
	stateOpenedViews: 'Opened · {n} views left',
	charsLeft: 'About {n} characters left',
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
	deleteFailed: 'The secret could not be deleted. Try again in a moment.',
	deleteUnknown:
		'The server did not answer, so the secret may be deleted already. Try again to make sure.',
	cancel: 'Cancel',
	// ConfirmSheet on the manage page: the sheet heading and the hold key.
	holdToDelete: 'Hold to delete permanently',
	holdHint: 'Press and hold Space or Enter, or press it twice.',
	pressAgainToDelete: 'Press again to delete',
	deleting: 'Deleting…',
	deleted: 'The secret has been deleted.',
	titleDeleted: 'Secret deleted',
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
	limitsFailed:
		'The limits could not be loaded. Check the connection and try again.',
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
		'Someone asked you for a secret through {name}. What you send, text or files, is encrypted in this browser, and only they can open it.',
	respondButton: 'Send response',
	respondFailed: 'The response could not be sent. Try again in a moment.',
	respondGoneTitle: 'This request is not available',
	respondGoneLead:
		'It may have been answered already, have expired, or the link may be incomplete. Ask the person who sent it for a new one.',
	respondLocked:
		'Sending has started, so your answer cannot change now. Try again to finish it.',
	respondMaybeSent:
		'Your answer may have arrived already. Ask the person who requested it before you send it again.',
	respondHeld:
		'An earlier try still holds this request. Wait 2 minutes and try again.',
	keyMismatchTitle: 'This link does not match the request',
	keyMismatchLead:
		'Something changed the link on its way here. Nothing was sent. Do not use it: ask for a new link.',
	sentTitle: 'Sent',
	sentLead:
		'Only the person who asked can read it. It is deleted after they open it once.',
	actionFailed: 'Failed',
	tryAgain: 'Try again',
	openTitle: 'Open the answer to your request',
	openLead:
		'If someone has answered, you can open it once, and it is deleted right after.',
	openButton: 'Open the answer',
	openGoneTitle: 'This answer is not available',
	openGoneLead:
		'It may not have been answered yet. It may also have been opened already or the request may have expired. You can open this same private link again later to check.',
	checkAgain: 'Check again',
	brokenTitle: 'This private link is not valid',
	brokenLead:
		'The answer can only be opened with it. Open the exact private link you kept when you created the request.',
	answerTitle: 'Here is your answer',
	answerGone:
		'This was the only view: the answer has been deleted from the server.',
	copyAnswer: 'Copy answer',
	introWhoTitle: 'Who sees what',
	introSample: 'Hello, world',
	introYou: 'You',
	introYouText:
		'You paste the secret. It is encrypted in this browser before it leaves.',
	introServer: 'The server',
	introServerText:
		'It stores the encrypted text, its approximate size, the dates and your IP address to limit abuse. Never the key, the password or the file names.',
	introReader: 'The person you send it to',
	introReaderText:
		'They open the link, which carries the key. Then it is deleted, or earlier if it expires.',
	introAgentTitle: 'Or let your agent do it',
	introAgentText:
		'Connect sealbox over MCP and your agent can send a secret, ask someone for one, and use the answer without reading it.',
	introAgentCopy: 'Copy the configuration',
	introAgentLink: 'How to connect it',
	introAgentExample: 'Example of an agent asking for a password',
	introAgentAsk: '“Ask Ana for the database password and save it.”',
	introAgentStep1: 'Creates a link for Ana',
	introAgentStep2: 'Saves her answer to a file',
	introAgentSees: 'What your agent sees',
	introAgentNav: 'Use it from your agent',
	introQ1: 'What if someone opens the link before the right person?',
	introA1:
		'Whoever opens it first uses a view, and on a one-time link the secret is deleted as soon as it is revealed. Send the link and the key through different channels so only the recipient can open it.',
	introQ2: 'Can I get it back?',
	introA2:
		'No: the server only holds encrypted content and never has the key, so a secret that was opened, expired or deleted cannot be recovered. Create a new link and send it again.',
	introQ3: 'What does the password add?',
	introA3:
		'It is mixed with the key in your browser, so the link alone does not open the secret. Send it another way; a wrong guess only counts as a failed attempt and does not delete the secret.',
	introQ4: 'Can I run it myself?',
	introA4Lead: 'Yes, it is open source and runs from a container.',
	introA4Link: 'Setup and configuration are in the README.',

	// Theme picker (Material You dynamic colour).
	theme: 'Theme',
	themePresets: 'Colour',
	themeTerminal: 'Terminal',
	themeLacre: 'Lacre',
	themeCiruela: 'Ciruela',
	themeBrand: 'Brand colour',
	themeBlue: 'Blue',
	themeTeal: 'Teal',
	themeAmber: 'Amber',
	themeViolet: 'Violet',
	themeCustom: 'Custom colour',
	themeAppearance: 'Appearance',
	themeStyle: 'Style',
	themeNeutral: 'Neutral',
	themeMaterial: 'Material',
	themeLight: 'Light',
	themeDark: 'Dark',
	themeSystem: 'System',
} as const

export type Key = keyof typeof en
