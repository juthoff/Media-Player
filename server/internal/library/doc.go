// Package library holds the vocabulary the rest of the server speaks: the
// movies, series, seasons and episodes an index describes, the files they came
// from, the playback progress recorded against them, and the devices the
// household has paired in order to watch any of it.
//
// Its types hold no credential. Device and PairingAttempt carry identifiers,
// names and timestamps; the token hash a request is authenticated against and
// the two code hashes a pairing is resolved by never leave internal/storage, so
// nothing that renders one of these types can disclose one by accident.
//
// Two functions are the exception, and only since ADR 0010: a thumbnail's
// identifier is the whole of getImage's authentication, so ImageID mints a
// capability rather than a name and DeriveImageIDKey returns the secret it is
// minted under. An identifier may be shown to whoever may see the title it
// belongs to, and it is also the cached frame's filename, so whoever can list
// the cache directory holds it too — ADR 0012 records why that is accepted;
// the key is shown to nobody, and neither is ever logged. ImageID refuses any
// key DeriveImageIDKey could not have returned, with ErrNoImageIDKey, rather
// than mint an id anyone could recompute.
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
