// Package webhooks verifies the signature of the events Eidos sends to a
// webhook endpoint and decodes them.
//
// Read the raw request body before any JSON decoding, pass it untouched to
// Verify together with the SignatureHeader value (Eidos-Signature) and the endpoint's signing
// value, and answer 2xx quickly. Deliveries are at-least-once: discard
// repeated event ids. The package does not use the API client.
package webhooks
