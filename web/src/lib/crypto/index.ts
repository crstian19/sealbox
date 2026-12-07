/**
 * Public API for sealbox suite 1 crypto.
 *
 * Re-exports only the public surface from each module.
 * sealWithNonce is intentionally NOT exported here — it is internal
 * to envelope.ts and must not be reachable from the public API.
 */

// ── base64url encoding (b64u.ts) ────────────────────────────────────────────
export { decode, encode } from './b64u'

// ── envelope sealing and opening (envelope.ts) ───────────────────────────────
export {
	AAD_PREFIX,
	aad,
	ErrInvalidEnvelope,
	ErrInvalidKDF,
	ID_SIZE,
	KEY_SIZE,
	NONCE_SIZE,
	open,
	SUITE,
	seal,
	TAG_SIZE,
	VERSION,
} from './envelope'

// ── key schedule (keys.ts) ───────────────────────────────────────────────────
export type { KDFDesc, Keys } from './keys'
export {
	defaultKDF,
	deriveKeys,
	encKey,
	fileKey,
	kdfDescBytes,
	kdfDescSet,
	lookupToken,
	passwordKey,
	readToken,
	root,
	tokenHash,
	validateKDF,
} from './keys'

// ── Padmé padding (padding.ts) ───────────────────────────────────────────────
export { ErrInvalidPadding, pad, paddedLen, padme, unpad } from './padding'
// ── payload marshalling (payload.ts) ─────────────────────────────────────────
export type { FileEntry, Kind, Payload } from './payload'
export {
	ErrInvalidPayload,
	ErrUnknownKind,
	marshal,
	unmarshal,
} from './payload'
// ── STREAM file encryption (stream.ts) ───────────────────────────────────────
export {
	blobSize,
	CHUNK_SIZE,
	chunkOffset,
	decryptFile,
	ErrFileLengthMismatch,
	ErrStreamAuth,
	ErrStreamBadPadding,
	ErrStreamMissingLast,
	ErrStreamTooShort,
	ErrStreamTrailingData,
	ErrStreamTruncated,
	encryptFile,
	FILE_NONCE_SIZE,
} from './stream'
// ── request flow / suite 2 ───────────────────────────────────────────────────
// Suite 2 (suite2.ts) is intentionally NOT re-exported here: @hpke/core is a
// large dependency and the share pages must never load it. The request pages
// import it lazily instead: `await import('#lib/crypto/suite2.ts')`. Suite 2
// mirrors the Go internal/suite2 package.
