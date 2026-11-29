package deepai

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
)

// X-DeepAI-Code-Proof generation (lane 8 protocol addition).
//
// The desktop client produces the value via the bundled native helper
// "resource-monitor --attest", which signs a JSON input with the build key and
// outputs 24-64 hex chars. Two input shapes:
//
//	check-in proof (/theos): {"n": nonce | "", "a": sha256(apiKey), "m": machine fingerprint,
//	                         "i": instance, "v": app version}
//	call label (inference):  {"n": last acked check-in nonce, "b": sha256(request body)}
//
// The gateway does not hold the build key, so whether a real attestation can be
// produced depends on the operator installing the helper. The behavior is
// therefore an explicit three-mode config (DEEPAI_PROOF) rather than silent
// fabrication:
//
//	off    omit the header (upstream did not enforce it as of 2026-11-25)
//	random send 32 random hex chars: protocol-shape alignment only
//	helper invoke DEEPAI_PROOF_HELPER to produce a real attestation; any
//	       failure (missing binary / timeout / malformed output) omits the
//	       header, mirroring the desktop "helper unavailable -> omit" behavior
const (
	ProofModeOff    = "off"
	ProofModeRandom = "random"
	ProofModeHelper = "helper"
)

// proofTimeout is the per-call budget for the helper (matches the desktop 5s).
const proofTimeout = 5 * time.Second

// proofValuePattern is the hex length range accepted upstream (24-64).
var proofValuePattern = regexp.MustCompile("^[0-9a-f]{24,64}$")

// ProofConfig decides whether and how the X-DeepAI-Code-Proof header is produced.
type ProofConfig struct {
	Mode   string // off | random | helper ("" means off)
	Helper string // binary path for Mode=helper
}

// ProofConfigFromEnv reads DEEPAI_PROOF / DEEPAI_PROOF_HELPER.
func ProofConfigFromEnv() ProofConfig {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("DEEPAI_PROOF")))
	if mode == "" {
		mode = ProofModeOff
	}
	return ProofConfig{Mode: mode, Helper: strings.TrimSpace(os.Getenv("DEEPAI_PROOF_HELPER"))}
}

// Normalize folds unknown modes to off (better to omit a header than send an
// unexplained one).
func (p ProofConfig) Normalize() ProofConfig {
	switch p.Mode {
	case ProofModeRandom:
		return p
	case ProofModeHelper:
		if p.Helper != "" {
			return p
		}
		// helper mode without a path: degrade to off and say so.
		log.Warn("DEEPAI_PROOF=helper but DEEPAI_PROOF_HELPER is not set; treating as off")
		return ProofConfig{Mode: ProofModeOff}
	default:
		if p.Mode != "" && p.Mode != ProofModeOff {
			log.Warnf("unknown DEEPAI_PROOF mode %q; treating as off", p.Mode)
		}
		return ProofConfig{Mode: ProofModeOff}
	}
}

// Enabled reports whether the header should be produced at all.
func (p ProofConfig) Enabled() bool {
	m := p.Normalize().Mode
	return m == ProofModeRandom || m == ProofModeHelper
}

// SignProof produces an attestation value for the input; "" means omit the header.
func (p ProofConfig) SignProof(input map[string]any) string {
	cfg := p.Normalize()
	switch cfg.Mode {
	case ProofModeRandom:
		// 16 bytes = 32 hex chars, inside the valid 24-64 range.
		var buf [16]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return ""
		}
		return hex.EncodeToString(buf[:])
	case ProofModeHelper:
		return runProofHelper(cfg.Helper, input)
	default:
		return ""
	}
}

// runProofHelper invokes the operator-provided helper. Failure semantics match
// the desktop: binary missing / no output within 5s / output not 24-64 hex
// chars all return "" (omit the header) and never fail the request itself.
func runProofHelper(path string, input map[string]any) string {
	// Only absolute paths, normalized with filepath.Clean: the path comes from
	// operator config, not request data, but there is no reason to let relative
	// paths or ".." resolve here.
	if !filepath.IsAbs(path) {
		log.Warnf("DEEPAI_PROOF_HELPER must be an absolute path; omitting proof header (path=%q)", path)
		return ""
	}
	target := filepath.Clean(path)
	raw, err := json.Marshal(input)
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), proofTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, target, "--attest")
	cmd.Stdin = bytes.NewReader(raw)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	value := strings.ToLower(strings.TrimSpace(string(out)))
	if !proofValuePattern.MatchString(value) {
		return ""
	}
	return value
}

// sha256Hex is the "a"/"b" field encoder for attestation inputs.
func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ProofCheckInValue produces the /theos check-in proof; "" means omit.
func ProofCheckInValue(cfg ProofConfig, apiKey, machineFingerprint, instance, nonce string) string {
	if !cfg.Enabled() {
		return ""
	}
	return cfg.SignProof(map[string]any{
		"n": nonce,
		"a": sha256Hex([]byte(apiKey)),
		"m": machineFingerprint,
		"i": instance,
		"v": AppVersion,
	})
}

// ProofCallValue produces the model-call request label; "" means omit.
//
// "n" is the last acked check-in nonce (not merely the latest challenge): a
// challenge the upstream has not confirmed yet must not enter the attestation
// input.
func ProofCallValue(cfg ProofConfig, ackedNonce string, body []byte) string {
	if !cfg.Enabled() {
		return ""
	}
	return cfg.SignProof(map[string]any{
		"n": ackedNonce,
		"b": sha256Hex(body),
	})
}
