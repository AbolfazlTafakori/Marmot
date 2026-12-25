package tls

import (
	"crypto/ecdh"
	"crypto/rand"
	stdtls "crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"

	"marmot/internal/transport"
)

// Encrypted ClientHello (ECH, RFC 9849). The client encrypts its real
// ClientHello — including the inner server name — to a public key the server
// publishes, and shows only the config's public_name on the wire. A network
// that reads the outer ClientHello sees the cover name, never the inner one.
//
// Marmot controls both ends, so the server generates an ECH key, keeps the
// private half (the ech_key option) and hands the public ECHConfigList to
// dialers (the ech option). TLS here stays camouflage: Noise still
// authenticates the peer, so ECH only hides the server name from inspection.
//
// Only the one HPKE suite RFC 9849 requires of every client is offered:
// DHKEM(X25519, HKDF-SHA256) / HKDF-SHA256 / AES-128-GCM.
const (
	echVersion       = 0xfe0d // draft-ietf-tls-esni / RFC 9849
	echKEMX25519     = 0x0020
	echKDFHKDFSHA256 = 0x0001
	echAEADAES128GCM = 0x0001
	// echMaxNameLength guides the client's inner-name padding. A fixed value
	// keeps every config byte-identical for a given public name.
	echMaxNameLength = 64
)

// GenerateECHKey makes one ECH key for a server. publicName is the cover name
// shown in the clear (the outer SNI the client presents). It returns the
// base64 ECHConfigList to give dialers as the "ech" option and the base64
// private key to keep on the server as the "ech_key" option.
func GenerateECHKey(publicName string) (configList, privateKey string, err error) {
	if l := len(publicName); l < 1 || l > 255 {
		return "", "", fmt.Errorf("tls: ech public name must be 1..255 bytes, got %d", l)
	}
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	var idByte [1]byte
	if _, err := rand.Read(idByte[:]); err != nil {
		return "", "", err
	}
	cfg := marshalECHConfig(idByte[0], priv.PublicKey().Bytes(), publicName)
	return base64.StdEncoding.EncodeToString(wrapConfigList(cfg)),
		base64.StdEncoding.EncodeToString(priv.Bytes()), nil
}

// marshalECHConfig builds one ECHConfig (RFC 9849 §4): version, then a
// length-prefixed body of the HPKE key config, the maximum name length, the
// public name and an empty extension list.
func marshalECHConfig(configID byte, publicKey []byte, publicName string) []byte {
	var body []byte
	body = append(body, configID)
	body = binary.BigEndian.AppendUint16(body, echKEMX25519)
	body = appendU16Vec(body, publicKey) // HpkePublicKey public_key<1..2^16-1>
	// cipher_suites<4..2^16-1>: one (kdf_id, aead_id) pair.
	var suites []byte
	suites = binary.BigEndian.AppendUint16(suites, echKDFHKDFSHA256)
	suites = binary.BigEndian.AppendUint16(suites, echAEADAES128GCM)
	body = appendU16Vec(body, suites)
	body = append(body, echMaxNameLength)
	body = appendU8Vec(body, []byte(publicName))  // public_name<1..255>
	body = binary.BigEndian.AppendUint16(body, 0) // extensions<0..2^16-1>, empty

	out := binary.BigEndian.AppendUint16(nil, echVersion)
	out = binary.BigEndian.AppendUint16(out, uint16(len(body)))
	return append(out, body...)
}

// wrapConfigList wraps one ECHConfig in a length-prefixed ECHConfigList.
func wrapConfigList(cfg []byte) []byte {
	return append(binary.BigEndian.AppendUint16(nil, uint16(len(cfg))), cfg...)
}

// singleConfigFromList returns the one ECHConfig inside a single-entry
// ECHConfigList. The stdlib server wants a bare ECHConfig (no list wrapper)
// in EncryptedClientHelloKey.Config, byte-for-byte equal to what clients use.
func singleConfigFromList(list []byte) ([]byte, error) {
	if len(list) < 2 {
		return nil, errors.New("tls: ech config list too short")
	}
	if int(binary.BigEndian.Uint16(list)) != len(list)-2 {
		return nil, errors.New("tls: ech config list length mismatch")
	}
	cfg := list[2:]
	if len(cfg) < 4 || int(binary.BigEndian.Uint16(cfg[2:]))+4 != len(cfg) {
		return nil, errors.New("tls: ech config list must hold exactly one config")
	}
	return cfg, nil
}

// clientECHConfigList decodes the dialer's "ech" option into a serialized
// ECHConfigList for uTLS, or nil when ECH is not configured.
func clientECHConfigList(opts map[string]any) ([]byte, error) {
	s, err := transport.StringOption(opts, "ech", "")
	if err != nil || s == "" {
		return nil, err
	}
	list, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("tls: ech option is not valid base64: %w", err)
	}
	if _, err := singleConfigFromList(list); err != nil {
		return nil, err
	}
	return list, nil
}

// echServerKeys builds the server's ECH keys from the listen options "ech"
// (the ECHConfigList clients also get) and "ech_key" (the private key). It
// returns nil when neither is set, and an error when only one is.
func echServerKeys(opts map[string]any) ([]stdtls.EncryptedClientHelloKey, error) {
	listB64, err := transport.StringOption(opts, "ech", "")
	if err != nil {
		return nil, err
	}
	keyB64, err := transport.StringOption(opts, "ech_key", "")
	if err != nil {
		return nil, err
	}
	if listB64 == "" && keyB64 == "" {
		return nil, nil
	}
	if listB64 == "" || keyB64 == "" {
		return nil, errors.New("tls: ech needs both ech and ech_key")
	}
	list, err := base64.StdEncoding.DecodeString(listB64)
	if err != nil {
		return nil, fmt.Errorf("tls: ech is not valid base64: %w", err)
	}
	cfg, err := singleConfigFromList(list)
	if err != nil {
		return nil, err
	}
	key, err := base64.StdEncoding.DecodeString(keyB64)
	if err != nil {
		return nil, fmt.Errorf("tls: ech_key is not valid base64: %w", err)
	}
	return []stdtls.EncryptedClientHelloKey{{Config: cfg, PrivateKey: key}}, nil
}

func appendU8Vec(dst, v []byte) []byte { return append(append(dst, byte(len(v))), v...) }
func appendU16Vec(dst, v []byte) []byte {
	return append(binary.BigEndian.AppendUint16(dst, uint16(len(v))), v...)
}
