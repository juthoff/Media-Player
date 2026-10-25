package scanner

// TierLogKeys exposes tierLogKeys to the external scanner_test package, so
// status_test.go can hold its droppedByTierLog struct to the keys run actually
// logs instead of trusting a second hand-kept list.
var TierLogKeys = tierLogKeys
