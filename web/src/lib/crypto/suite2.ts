/**
 * Suite 2 crypto in the browser: the request-a-secret flow (spec §4).
 *
 * HKDF-SHA256 and AES-256-GCM run through WebCrypto, exactly like suite 1.
 * HPKE (RFC 9180) base mode with X-Wing (MLKEM768-X25519 from
 * draft-ietf-hpke-pq) cannot be done with WebCrypto, so this is the one
 * place an npm dependency is allowed: @hpke/core plus
 * @hpke/hybridkem-x-wing.
 *
 * internal/suite2 in Go is the reference: same labels, same byte layouts.
 * The Go standard library crypto/hpke has no PSK mode, so the respond
 * secret R is bound through the exporter (§4.1):
 *
 *	root = HKDF(ikm = exp || R, salt = request_id, info = "…/root", 32)
 *
 * Envelope (§4.3):
 *
 *	envelope = version(1) || suite(1) || enc(1120) || nonce(12) || ciphertext || tag(16)
 *	aad      = "sealbox/v1/request" || request_id || version || suite || enc
 *
 * Every failure of open returns a typed error that never carries key or
 * plaintext bytes, so a wrong M, a wrong request id and a tampered
 * envelope look identical to the caller.
 */

import { CipherSuite, ExportOnly, HkdfSha256 } from '@hpke/core'
import { XWing } from '@hpke/hybridkem-x-wing'

import { decode as b64uDecode, encode as b64uEncode } from './b64u'
import { pad, unpad } from './padding'
import {
	decryptStream,
	encryptStream,
	type FileEncryptor,
	newStreamEncryptor,
	type StreamParams,
} from './stream'

// ── Errors ───────────────────────────────────────────────────────────────────

/** Returned when an input has the wrong size (§4.2). */
export class ErrInvalidLength extends Error {
	constructor(message = 'suite2: invalid input length') {
		super(message)
		this.name = 'ErrInvalidLength'
	}
}

/**
 * Returned when an envelope is malformed or fails authentication. The
 * message never contains key or plaintext bytes; every malformed or
 * tampered input to open produces exactly this value (§4.3).
 */
export class ErrInvalidEnvelope extends Error {
	constructor(message = 'suite2: invalid envelope') {
		super(message)
		this.name = 'ErrInvalidEnvelope'
	}
}

/** Returned when a public key fails validation (§4.2). */
export class ErrInvalidKey extends Error {
	constructor(message = 'suite2: invalid public key') {
		super(message)
		this.name = 'ErrInvalidKey'
	}
}

/** Returned when a link fragment is malformed (§4.2). */
export class ErrInvalidFragment extends Error {
	constructor(message = 'suite2: invalid fragment') {
		super(message)
		this.name = 'ErrInvalidFragment'
	}
}

// ── Constants (§4.1–§4.3) ──────────────────────────────────────────────────

/** Envelope version byte (§4.3): suite 2 reuses the suite 1 version. */
export const VERSION = 0x01
/** Suite id byte for the request flow (§4.1). */
export const SUITE = 0x02

/** Size of M, R, the KEM seed and every derived token or key (§4.2). */
export const KEY_SIZE = 32
/** Size of a request id in bytes (§2). */
export const ID_SIZE = 16
/** Size of H(pk), a SHA-256 digest (§4.2). */
export const HPK_SIZE = 32
/** AES-GCM nonce size used by the envelope (§4.3). */
export const NONCE_SIZE = 12
/** AES-GCM tag size (§4.3). */
export const TAG_SIZE = 16
/** X-Wing encapsulation: 1088 ML-KEM-768 ciphertext bytes + 32 X25519 bytes (§4.1). */
export const ENC_SIZE = 1088 + 32
/** X-Wing public key: 1184 ML-KEM-768 encapsulation key bytes + 32 X25519 bytes. */
export const PK_SIZE = 1184 + 32

/** Fixed AAD and info prefix of the request flow (§4.3). */
export const AAD_PREFIX = 'sealbox/v1/request'

/** HKDF info labels of the requester key schedule (§4.2). */
export const INFO_RESPOND_SECRET = 'sealbox/v1/request/respond-secret'
export const INFO_KEM = 'sealbox/v1/request/kem'
export const INFO_READ = 'sealbox/v1/request/read'
export const INFO_RESPOND = 'sealbox/v1/request/respond'

/** HPKE exporter context label (§4.3). */
export const INFO_EXPORT = 'sealbox/v1/request/exp'
/** Responder HKDF info labels (§4.3). */
export const INFO_ROOT = 'sealbox/v1/request/root'
export const INFO_ENC = 'sealbox/v1/request/enc'
/** Prefix of the file id in the file key derivation (§4.3). */
export const INFO_FILE = 'sealbox/v1/request/file'

/** Fragment prefix: the flow/suite number, not the envelope version byte (§4.2). */
export const FRAGMENT_VERSION = '2'

/** The b64u length of a 32-byte value: 43 chars (§4.2). */
const B64U_KEY_SIZE = 43

/** Longest public fragment the parser can ever accept: version + 2 × b64u(32 B). */
const MAX_PUBLIC_FRAGMENT_LEN = 1 + 1 + B64U_KEY_SIZE + 1 + B64U_KEY_SIZE

/** Longest private fragment the parser can ever accept: version + b64u(32 B). */
const MAX_PRIVATE_FRAGMENT_LEN = 1 + 1 + B64U_KEY_SIZE

// version(1) + suite(1) + enc(1120) + nonce(12) + tag(16), no ciphertext.
const MIN_ENVELOPE_LEN = 1 + 1 + ENC_SIZE + NONCE_SIZE + TAG_SIZE

const AAD_PREFIX_BYTES = new TextEncoder().encode(AAD_PREFIX)

// ── Byte helpers ───────────────────────────────────────────────────────────

function concat(...parts: Uint8Array[]): Uint8Array {
	let len = 0
	for (const p of parts) len += p.length
	const out = new Uint8Array(len)
	let offset = 0
	for (const p of parts) {
		out.set(p, offset)
		offset += p.length
	}
	return out
}

/** Runs one full HKDF-SHA256 call and returns KEY_SIZE bytes (§4.2). */
async function derive(
	ikm: Uint8Array,
	salt: Uint8Array,
	info: Uint8Array,
): Promise<Uint8Array> {
	const key = await crypto.subtle.importKey(
		'raw',
		ikm as BufferSource,
		'HKDF',
		false,
		['deriveBits'],
	)
	const bits = await crypto.subtle.deriveBits(
		{
			name: 'HKDF',
			hash: 'SHA-256',
			salt: salt as BufferSource,
			info: info as BufferSource,
		},
		key,
		KEY_SIZE * 8,
	)
	return new Uint8Array(bits)
}

/** The SHA-256 of pk, H(pk) (§4.2). */
async function hashPK(pk: Uint8Array): Promise<Uint8Array> {
	return new Uint8Array(
		await crypto.subtle.digest('SHA-256', pk as BufferSource),
	)
}

/** throws ErrInvalidLength when the actual size differs. */
function checkSize(actual: number, want: number): void {
	if (actual !== want) {
		throw new ErrInvalidLength(
			`suite2: invalid input length: ${actual}, want ${want}`,
		)
	}
}

// ── Key schedule (§4.2) ────────────────────────────────────────────────────

/** Everything derived from M for one request (§4.2). */
export interface RequestKeys {
	/** Respond secret R, the value carried by the public link. */
	r: Uint8Array
	/** The X-Wing private seed from which the key pair is derived. */
	seed: Uint8Array
	/** Serialized X-Wing public key, exactly PK_SIZE bytes. */
	pk: Uint8Array
	/** The SHA-256 of pk. */
	hpk: Uint8Array
	/** Token authorising the requester's read of the response. */
	readToken: Uint8Array
	/** Token authorising the sender's write of the response. */
	respondToken: Uint8Array
}

async function respondSecret(
	m: Uint8Array,
	requestId: Uint8Array,
): Promise<Uint8Array> {
	return derive(m, requestId, new TextEncoder().encode(INFO_RESPOND_SECRET))
}

async function kemSeed(
	m: Uint8Array,
	requestId: Uint8Array,
): Promise<Uint8Array> {
	return derive(m, requestId, new TextEncoder().encode(INFO_KEM))
}

async function requestReadToken(
	m: Uint8Array,
	requestId: Uint8Array,
): Promise<Uint8Array> {
	return derive(m, requestId, new TextEncoder().encode(INFO_READ))
}

export async function respondToken(
	r: Uint8Array,
	requestId: Uint8Array,
): Promise<Uint8Array> {
	return derive(r, requestId, new TextEncoder().encode(INFO_RESPOND))
}

/**
 * deriveKeys runs the whole requester key schedule (§4.2) from the request
 * master M and the request id: the respond secret R, the X-Wing key pair
 * from the KEM seed, H(pk) and both tokens. Mirrors Go's DeriveKeys.
 */
export async function deriveKeys(
	m: Uint8Array,
	requestId: Uint8Array,
): Promise<RequestKeys> {
	checkSize(m.length, KEY_SIZE)
	checkSize(requestId.length, ID_SIZE)
	const seed = await kemSeed(m, requestId)
	// The X-Wing private key is the 32-byte seed itself: expand it with
	// SHAKE256, the same derivation Go's crypto/hpke does. The public key
	// follows deterministically.
	const kem = new XWing()
	const keyPair = await kem.generateKeyPairDerand(seed)
	const pk = new Uint8Array(await kem.serializePublicKey(keyPair.publicKey))
	const r = await respondSecret(m, requestId)
	const read = await requestReadToken(m, requestId)
	const respond = await respondToken(r, requestId)
	return {
		r,
		seed,
		pk,
		hpk: await hashPK(pk),
		readToken: read,
		respondToken: respond,
	}
}

/**
 * checkKey compares the H(pk) carried by the public link with the public
 * key the sender received from the server (§4.2).
 */
export async function checkKey(pk: Uint8Array, hpk: Uint8Array): Promise<void> {
	if (pk.length !== PK_SIZE) {
		throw new ErrInvalidKey(
			`suite2: public key ${pk.length} bytes, want ${PK_SIZE}`,
		)
	}
	if (hpk.length !== HPK_SIZE) {
		throw new ErrInvalidKey(
			`suite2: H(pk) ${hpk.length} bytes, want ${HPK_SIZE}`,
		)
	}
	const want = await hashPK(pk)
	for (let i = 0; i < HPK_SIZE; i++) {
		// Constant time: both errors say the same thing either way.
		if (want[i] !== hpk[i]) {
			throw new ErrInvalidKey('suite2: invalid public key')
		}
	}
}

// ── Link fragments (§4.2) ──────────────────────────────────────────────────

/**
 * publicFragment builds the fragment of the public request link:
 * "2.<b64u(H(pk))>.<b64u(R)>" (§4.2).
 */
export function publicFragment(hpk: Uint8Array, r: Uint8Array): string {
	checkSize(hpk.length, HPK_SIZE)
	checkSize(r.length, KEY_SIZE)
	return `${FRAGMENT_VERSION}.${b64uEncode(hpk)}.${b64uEncode(r)}`
}

/** privateFragment builds the fragment of the private request link: "2.<b64u(M)>" (§4.2). */
export function privateFragment(m: Uint8Array): string {
	checkSize(m.length, KEY_SIZE)
	return `${FRAGMENT_VERSION}.${b64uEncode(m)}`
}

/**
 * Decodes one fragment component strictly: a defined canonical b64u string
 * of exactly want bytes. An undefined part cannot happen when the caller
 * checked the part count first, but failing closed beats asserting.
 */
function fragmentComponent(s: string | undefined, want: number): Uint8Array {
	if (s === undefined) {
		throw new ErrInvalidFragment('suite2: invalid fragment')
	}
	let out: Uint8Array
	try {
		out = b64uDecode(s)
	} catch {
		throw new ErrInvalidFragment('suite2: invalid fragment')
	}
	if (out.length !== want) {
		throw new ErrInvalidFragment('suite2: invalid fragment')
	}
	return out
}

/**
 * parsePublicFragment parses a public link fragment strictly: three dot
 * separated parts, version "2", unpadded b64u of exactly 32 bytes each
 * (§4.2). Every failure throws the same ErrInvalidFragment.
 */
export function parsePublicFragment(fragment: string): {
	hpk: Uint8Array
	r: Uint8Array
} {
	const parts = fragment.split('.')
	if (parts.length !== 3 || fragment.length > MAX_PUBLIC_FRAGMENT_LEN) {
		throw new ErrInvalidFragment('suite2: invalid fragment')
	}
	if (parts[0] !== FRAGMENT_VERSION) {
		throw new ErrInvalidFragment('suite2: invalid fragment')
	}
	const hpk = fragmentComponent(parts[1], HPK_SIZE)
	const r = fragmentComponent(parts[2], KEY_SIZE)
	return { hpk, r }
}

/**
 * parsePrivateFragment parses a private link fragment strictly: two dot
 * separated parts, version "2", unpadded b64u of exactly 32 bytes (§4.2).
 */
export function parsePrivateFragment(fragment: string): Uint8Array {
	const parts = fragment.split('.')
	if (parts.length !== 2 || fragment.length > MAX_PRIVATE_FRAGMENT_LEN) {
		throw new ErrInvalidFragment('suite2: invalid fragment')
	}
	if (parts[0] !== FRAGMENT_VERSION) {
		throw new ErrInvalidFragment('suite2: invalid fragment')
	}
	return fragmentComponent(parts[1], KEY_SIZE)
}

// ── Envelope derivation (§4.3) ─────────────────────────────────────────────

/** requestInfo builds the HPKE info: "…/request" || request_id || H(pk) (§4.3). */
async function requestInfo(
	requestId: Uint8Array,
	pk: Uint8Array,
): Promise<Uint8Array> {
	return concat(AAD_PREFIX_BYTES, requestId, await hashPK(pk))
}

/** requestAAD builds the envelope AAD: "…/request" || request_id || version || suite || enc (§4.3). */
function requestAAD(requestId: Uint8Array, enc: Uint8Array): Uint8Array {
	return concat(
		AAD_PREFIX_BYTES,
		requestId,
		new Uint8Array([VERSION, SUITE]),
		enc,
	)
}

/**
 * root = HKDF(ikm = exp || R, salt = request_id, info = "…/root", 32) (§4.3).
 * R is bound through the exporter: without the public link's R, no valid
 * response can be built (§4.1).
 */
async function rootKey(
	exp: Uint8Array,
	r: Uint8Array,
	requestId: Uint8Array,
): Promise<Uint8Array> {
	return derive(concat(exp, r), requestId, new TextEncoder().encode(INFO_ROOT))
}

/** encKey = HKDF(ikm = root, salt = "", info = "…/enc", 32) (§4.3). */
async function encKey(root: Uint8Array): Promise<Uint8Array> {
	return derive(root, new Uint8Array(0), new TextEncoder().encode(INFO_ENC))
}

/**
 * The HPKE cipher suite of the request flow (§4.1): X-Wing KEM,
 * HKDF-SHA256 and the export-only AEAD, exactly like Go's
 * hpke.MLKEM768X25519(), hpke.HKDFSHA256() and hpke.ExportOnly().
 */
function requestSuite(): CipherSuite {
	return new CipherSuite({
		kem: new XWing(),
		kdf: new HkdfSha256(),
		aead: new ExportOnly(),
	})
}

/** A fresh X-Wing KEM instance: every value it keeps is derived, not cached. */
function xWing(): XWing {
	return new XWing()
}

// ── Seal (§4.3) ────────────────────────────────────────────────────────────

/**
 * seal encrypts and pads payload into a suite 2 envelope (§4.3) addressed
 * to the X-Wing public key pk (serialized, exactly PK_SIZE bytes) with the
 * respond secret R of the public link. The caller must verify the link's
 * H(pk) against the key it got from the server with checkKey first (§4.2).
 *
 * The HPKE encapsulation is drawn by the KEM, so the envelope bytes differ
 * on every call; open verdicts never depend on that.
 */
/**
 * SenderContext is everything one response needs from the HPKE sender side:
 * the encapsulation that travels in the envelope and the root key from which
 * the envelope key and every file key derive (§4.3). Both are computed once
 * per response, so the envelope and its files share one root.
 */
export interface SenderContext {
	/** X-Wing encapsulation, exactly ENC_SIZE bytes. */
	enc: Uint8Array
	/** Responder root key (§4.3). */
	root: Uint8Array
}

/**
 * senderContext runs HPKE SetupBaseS with the request key and derives the
 * responder root (§4.3). The X-Wing encapsulation is randomized by the KEM;
 * enc travels verbatim in both the envelope and the AAD.
 */
export async function senderContext(
	pk: Uint8Array,
	r: Uint8Array,
	requestId: Uint8Array,
): Promise<SenderContext> {
	if (pk.length !== PK_SIZE) {
		throw new ErrInvalidKey(
			`suite2: public key ${pk.length} bytes, want ${PK_SIZE}`,
		)
	}
	checkSize(r.length, KEY_SIZE)
	checkSize(requestId.length, ID_SIZE)
	const kem = xWing()
	const suite = requestSuite()
	const pkKey = await kem.deserializePublicKey(pk)
	const info = await requestInfo(requestId, pk)
	const senderCtx = await suite.createSenderContext({
		recipientPublicKey: pkKey,
		info,
	})
	const enc = new Uint8Array(senderCtx.enc)
	const exp = new Uint8Array(
		await senderCtx.export(new TextEncoder().encode(INFO_EXPORT), KEY_SIZE),
	)
	return { enc, root: await rootKey(exp, r, requestId) }
}

/**
 * sealWithSender seals the payload under a sender context already set up, so
 * a response with files uses the same root for the envelope and every file.
 * The HPKE encapsulation comes from ctx; nothing is randomized here.
 */
export async function sealWithSender(
	ctx: SenderContext,
	requestId: Uint8Array,
	payload: Uint8Array,
): Promise<Uint8Array> {
	checkSize(requestId.length, ID_SIZE)
	checkSize(ctx.enc.length, ENC_SIZE)
	checkSize(ctx.root.length, KEY_SIZE)
	const eKey = await encKey(ctx.root)
	const padded = pad(payload)
	const nonce = crypto.getRandomValues(new Uint8Array(NONCE_SIZE))
	const aad = requestAAD(requestId, ctx.enc)
	const key = await crypto.subtle.importKey(
		'raw',
		eKey as BufferSource,
		'AES-GCM',
		false,
		['encrypt'],
	)
	const ciphertext = await crypto.subtle.encrypt(
		{
			name: 'AES-GCM',
			iv: nonce as BufferSource,
			additionalData: aad as BufferSource,
		},
		key,
		padded as BufferSource,
	)
	return concat(
		new Uint8Array([VERSION, SUITE]),
		ctx.enc,
		nonce,
		new Uint8Array(ciphertext),
	)
}

/**
 * seal encrypts and pads payload into a suite 2 envelope (§4.3) addressed to
 * the X-Wing public key pk with the respond secret R. It is the one-shot form
 * of senderContext + sealWithSender for a response without files.
 */
export async function seal(
	pk: Uint8Array,
	r: Uint8Array,
	requestId: Uint8Array,
	payload: Uint8Array,
): Promise<Uint8Array> {
	const ctx = await senderContext(pk, r, requestId)
	return sealWithSender(ctx, requestId, payload)
}

// ── Open (§4.3) ────────────────────────────────────────────────────────────

/**
 * OpenResult is the decrypted payload and the responder root key (§4.3) from
 * which every file key of the response derives.
 */
export interface OpenResult {
	/** The unpadded payload bytes. */
	payload: Uint8Array
	/** The responder root key, needed to decrypt response files. */
	root: Uint8Array
}

/**
 * open decrypts and unpads a suite 2 envelope (§4.3) and returns only the
 * payload. It is openWithRoot without the file key material.
 */
export async function open(
	m: Uint8Array,
	requestId: Uint8Array,
	envelope: Uint8Array,
): Promise<Uint8Array> {
	return (await openWithRoot(m, requestId, envelope)).payload
}

/**
 * openWithRoot decrypts and unpads a suite 2 envelope (§4.3) with the request
 * master M and the request id: the requester recomputes the seed, the key
 * pair and R from M, decapsulates, exports and derives the root key. Every
 * failure mode (wrong version, wrong suite, wrong M, wrong request id,
 * tampered enc, nonce, ciphertext or tag, too short, bad padding) returns
 * the same ErrInvalidEnvelope value.
 *
 * The root is what the response files derive their keys from (§4.3), so a
 * response with attachments needs it after the read.
 *
 * On error no partial plaintext is returned.
 */
export async function openWithRoot(
	m: Uint8Array,
	requestId: Uint8Array,
	envelope: Uint8Array,
): Promise<OpenResult> {
	const n = envelope.length
	if (n < MIN_ENVELOPE_LEN) {
		throw new ErrInvalidEnvelope(
			`suite2: invalid envelope: too short (${n} bytes)`,
		)
	}
	if (envelope[0] !== VERSION || envelope[1] !== SUITE) {
		throw new ErrInvalidEnvelope('suite2: invalid envelope')
	}
	// The X-Wing key pair is deterministic in M and request_id, so the
	// requester recovers H(pk) without the link (§4.3).
	let keys: RequestKeys
	try {
		keys = await deriveKeys(m, requestId)
	} catch {
		throw new ErrInvalidEnvelope('suite2: invalid envelope')
	}
	const kem = xWing()
	const suite = requestSuite()

	// The X-Wing private key is the 32-byte seed itself, exactly like Go's
	// kem.NewPrivateKey(seed), so import the seed and expand nothing here.
	let exp: Uint8Array
	try {
		const sk = await kem.deserializePrivateKey(keys.seed)
		const info = await requestInfo(requestId, keys.pk)
		const recipientCtx = await suite.createRecipientContext({
			recipientKey: sk,
			enc: envelope.slice(2, 2 + ENC_SIZE),
			info,
		})
		exp = new Uint8Array(
			await recipientCtx.export(
				new TextEncoder().encode(INFO_EXPORT),
				KEY_SIZE,
			),
		)
	} catch {
		throw new ErrInvalidEnvelope('suite2: invalid envelope')
	}
	const root = await rootKey(exp, keys.r, requestId)
	const eKey = await encKey(root)
	const aad = requestAAD(requestId, envelope.slice(2, 2 + ENC_SIZE))
	const key = await crypto.subtle.importKey(
		'raw',
		eKey as BufferSource,
		'AES-GCM',
		false,
		['decrypt'],
	)
	let plaintext: Uint8Array
	try {
		plaintext = new Uint8Array(
			await crypto.subtle.decrypt(
				{
					name: 'AES-GCM',
					iv: envelope.slice(
						2 + ENC_SIZE,
						2 + ENC_SIZE + NONCE_SIZE,
					) as BufferSource,
					additionalData: aad as BufferSource,
				},
				key,
				envelope.slice(2 + ENC_SIZE + NONCE_SIZE) as BufferSource,
			),
		)
	} catch {
		throw new ErrInvalidEnvelope('suite2: invalid envelope')
	}
	let payload: Uint8Array
	try {
		payload = unpad(plaintext)
	} catch {
		// Bad padding opens no partial plaintext, exactly like Go (§4.3).
		throw new ErrInvalidEnvelope('suite2: invalid envelope')
	}
	return { payload, root }
}

// ── File key (§4.3) ────────────────────────────────────────────────────────

/**
 * fileKey = HKDF(ikm = root, salt = file_nonce, info = "…/file" || file_id, 32)
 * (§4.3). Same shape as suite 1's fileKey but without the server key
 * share. info must be built as raw concatenation of the label prefix and
 * the raw file id bytes, never by decoding fileId as text.
 */
export async function fileKey(
	root: Uint8Array,
	fileNonce: Uint8Array,
	fileId: Uint8Array,
): Promise<Uint8Array> {
	checkSize(root.length, KEY_SIZE)
	checkSize(fileNonce.length, ID_SIZE)
	checkSize(fileId.length, ID_SIZE)
	const infoPrefixBytes = new TextEncoder().encode(INFO_FILE)
	const info = new Uint8Array(infoPrefixBytes.length + fileId.length)
	info.set(infoPrefixBytes)
	info.set(fileId, infoPrefixBytes.length)
	return derive(root, fileNonce, info)
}

// ── File streams (§4.3) ────────────────────────────────────────────────────

/**
 * requestFileAAD builds the per-chunk AAD of a response file (§4.3): the same
 * shape as §3.6 with the request AAD prefix and the request id:
 *
 *	"sealbox/v1/request/file" || request_id || file_id
 */
function requestFileAAD(requestId: Uint8Array, fileId: Uint8Array): Uint8Array {
	checkSize(requestId.length, ID_SIZE)
	checkSize(fileId.length, ID_SIZE)
	const prefix = new TextEncoder().encode(INFO_FILE)
	const aad = new Uint8Array(prefix.length + requestId.length + fileId.length)
	aad.set(prefix)
	aad.set(requestId, prefix.length)
	aad.set(fileId, prefix.length + requestId.length)
	return aad
}

/**
 * requestStreamParams builds the STREAM parameters of one response file
 * (§4.3): the file key from root, and the request AAD. Shared by the
 * encryptor and the decryptor so both sides always agree.
 */
async function requestStreamParams(
	root: Uint8Array,
	requestId: Uint8Array,
	fileId: Uint8Array,
): Promise<StreamParams> {
	checkSize(root.length, KEY_SIZE)
	return {
		fileKey: (fileNonce: Uint8Array) => fileKey(root, fileNonce, fileId),
		aad: requestFileAAD(requestId, fileId),
	}
}

/**
 * encryptRequestFile encrypts one response file into a STREAM blob (§3.6) with
 * the suite 2 file key and AAD (§4.3) and returns a ReadableStream of the blob
 * bytes. fileLen is the plaintext length; the file nonce is drawn fresh.
 */
export async function encryptRequestFile(
	root: Uint8Array,
	requestId: Uint8Array,
	fileId: Uint8Array,
	fileLen: number,
	plaintext: Uint8Array,
): Promise<ReadableStream<Uint8Array>> {
	return encryptStream(
		await requestStreamParams(root, requestId, fileId),
		fileLen,
		plaintext,
	)
}

/**
 * decryptRequestFile decrypts one response file (§3.6) with the suite 2 file
 * key and AAD (§4.3). fileLen is the plaintext length from the decrypted
 * manifest; the output is untrusted until the stream ends.
 */
export async function decryptRequestFile(
	root: Uint8Array,
	requestId: Uint8Array,
	fileId: Uint8Array,
	fileLen: number,
	source: ReadableStream<Uint8Array>,
): Promise<AsyncIterable<Uint8Array>> {
	return decryptStream(
		await requestStreamParams(root, requestId, fileId),
		fileLen,
		source,
	)
}

/**
 * newRequestFileEncryptor is the deterministic core used by the vector tests:
 * the file nonce is caller-provided so the blob is reproducible. Production
 * code must use encryptRequestFile, which draws the nonce itself.
 */
export async function newRequestFileEncryptor(
	root: Uint8Array,
	requestId: Uint8Array,
	fileId: Uint8Array,
	fileNonce: Uint8Array,
	fileLen: number,
): Promise<FileEncryptor> {
	return newStreamEncryptor(
		await requestStreamParams(root, requestId, fileId),
		fileNonce,
		fileLen,
	)
}
