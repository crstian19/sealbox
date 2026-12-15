//go:build integration

package valkeystore

// Test hooks for the integration tests that drive the stored-bytes account one
// script at a time (§9). The store API always pairs an account script
// with the record it belongs to, so the crash paths (a reserve whose record
// script never ran, a re-score after the reclaim already freed the entry) can
// only be reached by calling the scripts directly. None of this exists in a
// build without the integration tag.
var (
	ReserveStoredForTest    = reserveStored
	ReleaseStoredForTest    = releaseStored
	RescoreStoredForTest    = rescoreStored
	ExtendStoredForTest     = extendStored
	KeepStoredForTest       = keepStored
	ReclaimStoredForTest    = reclaimStoredBytes
	NewStoredMemberForTest  = newStoredMember
	StoredCounterKeyForTest = storedCounterKey
	StoredIndexKeyForTest   = storedIndexKey
)
