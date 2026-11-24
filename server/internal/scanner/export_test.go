package scanner

// TierLogKeys exposes tierLogKeys to the external scanner_test package, so
// status_test.go can hold its droppedByTierLog struct to the keys run actually
// logs instead of trusting a second hand-kept list.
var TierLogKeys = tierLogKeys

// SerializeHeavyFixture exposes serializeHeavyFixture to the external
// scanner_test package, so its cap-sized scenarios queue on the same
// heavyFixtureSlot as any internal one rather than on a second slot of their
// own.
var SerializeHeavyFixture = serializeHeavyFixture
