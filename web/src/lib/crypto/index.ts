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
// ── request flow / suite 2 (suite2.ts) ──────────────────────────────────────
// Suite 2 mirrors the Go internal/suite2 package; here its exports carry a
// Request prefix so both suites can share this public API without collisions.
export type { RequestKeys } from './suite2'
export {
	AAD_PREFIX as REQUEST_AAD_PREFIX,
	checkKey,
	deriveKeys as deriveRequestKeys,
	ENC_SIZE as REQUEST_ENC_SIZE,
	ErrInvalidEnvelope as ErrRequestInvalidEnvelope,
	ErrInvalidFragment as ErrRequestInvalidFragment,
	ErrInvalidKey as ErrRequestInvalidKey,
	ErrInvalidLength as ErrRequestInvalidLength,
	fileKey as requestFileKey,
	HPK_SIZE as REQUEST_HPK_SIZE,
	ID_SIZE as REQUEST_ID_SIZE,
	INFO_ENC as REQUEST_INFO_ENC,
	INFO_EXPORT as REQUEST_INFO_EXPORT,
	INFO_FILE as REQUEST_INFO_FILE,
	INFO_KEM as REQUEST_INFO_KEM,
	INFO_READ as REQUEST_INFO_READ,
	INFO_RESPOND as REQUEST_INFO_RESPOND,
	INFO_RESPOND_SECRET as REQUEST_INFO_RESPOND_SECRET,
	INFO_ROOT as REQUEST_INFO_ROOT,
	KEY_SIZE as REQUEST_KEY_SIZE,
	NONCE_SIZE as REQUEST_NONCE_SIZE,
	open as openRequest,
	PK_SIZE as REQUEST_PK_SIZE,
	parsePrivateFragment,
	parsePublicFragment,
	privateFragment,
	publicFragment,
	SUITE as REQUEST_SUITE,
	seal as sealRequest,
	TAG_SIZE as REQUEST_TAG_SIZE,
	VERSION as REQUEST_VERSION,
} from './suite2'
