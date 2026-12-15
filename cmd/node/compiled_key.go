package main

// The bundle builder replaces this file using a request-scoped Go overlay.
// The regular release binary contains no embedded identity. The ZIP builder
// overlays only the bootstrap key; the standalone builder overlays only its
// full provisioned identity.
var compiledBootstrapKey = ""
var compiledStandaloneNode = ""
