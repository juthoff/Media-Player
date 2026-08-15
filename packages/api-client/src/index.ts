// Public surface of @media-player/api-client.
//
// Re-exported wholesale rather than aliased schema by schema: a hand-written
// `type Movie = components["schemas"]["Movie"]` list is exactly the mirror of the
// contract that generating these types exists to eliminate, and it rots silently
// when the contract changes. Consumers reach the shapes through `components`,
// `paths` and `operations`.
//
// This file is the reason packages/api-client is not generated wholesale: it,
// package.json, tsconfig.json and README.md are hand-maintained, and only
// src/generated/ is rewritten by `make generate`.
export type * from "./generated/schema.js";
