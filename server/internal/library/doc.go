// Package library holds the vocabulary the rest of the server speaks: the
// movies, series, seasons and episodes an index describes, the files they came
// from, and the playback progress recorded against them.
//
// It performs no I/O. Nothing here opens a file, queries a database or touches
// the network, and nothing here imports another package of this server. That is
// deliberate: storage returns these types, the API layer renders them, and the
// scanner produces them, so a dependency in the other direction would make the
// domain answerable to whichever of them changed last.
//
// The types mirror the shapes in contracts/openapi.yaml without being generated
// from it. The generated types in internal/api/gen describe the wire format and
// change whenever the contract does; these describe what the index holds. Where
// the two agree it is because the contract was written to describe this domain,
// not because one is derived from the other.
//
// Nullability follows the contract: a pointer field is one the contract marks
// nullable or optional, and nil means the same thing there as it does here —
// the scanner has nothing to record, rather than zero.
package library
