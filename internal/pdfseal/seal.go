package pdfseal

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"time"

	"github.com/digitorus/pdf"
	"github.com/digitorus/pdfsign/sign"
	"github.com/digitorus/pdfsign/verify"
	"golang.org/x/crypto/pkcs12"
)

// Sealer signs PDFs digitally with one key and certificate.
type Sealer struct {
	Key   crypto.Signer
	Cert  *x509.Certificate
	Chain []*x509.Certificate // issuers, nearest first (may be empty)
}

// SealInfo is what the digital signature says about itself.
type SealInfo struct {
	Name, Location, Reason, Contact string
	At                              time.Time
}

// Seal adds a certification signature (the document may not change any
// more; filling in existing form fields stays allowed) over the whole file.
func (s *Sealer) Seal(pdfBytes []byte, info SealInfo) ([]byte, error) {
	if s == nil || s.Key == nil || s.Cert == nil {
		return nil, errors.New("no sealing key")
	}
	// pdfsign reads with its own parser: give it pdfcpu's tidy output.
	in, err := normalize(pdfBytes)
	if err != nil {
		return nil, err
	}
	rdr, err := pdf.NewReader(bytes.NewReader(in), int64(len(in)))
	if err != nil {
		return nil, fmt.Errorf("read for sealing: %w", err)
	}
	if info.At.IsZero() {
		info.At = time.Now()
	}
	var chains [][]*x509.Certificate
	if len(s.Chain) > 0 {
		chains = [][]*x509.Certificate{append([]*x509.Certificate{s.Cert}, s.Chain...)}
	}
	var out bytes.Buffer
	err = sign.Sign(bytes.NewReader(in), &out, rdr, int64(len(in)), sign.SignData{
		Signature: sign.SignDataSignature{
			Info:       sign.SignDataSignatureInfo{Name: info.Name, Location: info.Location, Reason: info.Reason, ContactInfo: info.Contact, Date: info.At},
			CertType:   sign.CertificationSignature,
			DocMDPPerm: sign.AllowFillingExistingFormFieldsAndSignaturesPerms,
		},
		Signer:            s.Key,
		DigestAlgorithm:   crypto.SHA256,
		Certificate:       s.Cert,
		CertificateChains: chains,
	})
	if err != nil {
		return nil, fmt.Errorf("seal: %w", err)
	}
	return out.Bytes(), nil
}

// Generate makes a new RSA-2048 key and a self-signed certificate valid
// for ten years, as PEM.
func Generate(commonName string) (keyPEM, certPEM []byte, err error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, nil, err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: commonName, Organization: []string{"Pocket Sign"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageContentCommitment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageEmailProtection},
		UnknownExtKeyUsage:    []asn1.ObjectIdentifier{{1, 3, 6, 1, 5, 5, 7, 3, 36}}, // document signing (RFC 9336)
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return keyPEM, certPEM, nil
}

// Load reads a key and certificate chain (leaf first) from PEM.
func Load(keyPEM, certPEM []byte) (*Sealer, error) {
	var key crypto.Signer
	for rest := keyPEM; ; {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			break
		}
		if k, err := parseKey(b); err == nil {
			key = k
			break
		}
	}
	if key == nil {
		return nil, errors.New("no private key found")
	}
	var certs []*x509.Certificate
	for rest := certPEM; ; {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			break
		}
		if b.Type == "CERTIFICATE" {
			c, err := x509.ParseCertificate(b.Bytes)
			if err != nil {
				return nil, err
			}
			certs = append(certs, c)
		}
	}
	return assemble(key, certs)
}

// FromPKCS12 reads a .p12/.pfx file and returns PEM for Load.
func FromPKCS12(p12 []byte, password string) (keyPEM, certPEM []byte, err error) {
	blocks, err := pkcs12.ToPEM(p12, password)
	if err != nil {
		return nil, nil, fmt.Errorf("open the certificate file: %w (is the password right?)", err)
	}
	var key crypto.Signer
	var certs []*x509.Certificate
	for _, b := range blocks {
		switch b.Type {
		case "PRIVATE KEY", "RSA PRIVATE KEY", "EC PRIVATE KEY":
			if k, err := parseKey(b); err == nil {
				key = k
			}
		case "CERTIFICATE":
			if c, err := x509.ParseCertificate(b.Bytes); err == nil {
				certs = append(certs, c)
			}
		}
	}
	s, err := assemble(key, certs)
	if err != nil {
		return nil, nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(s.Key)
	if err != nil {
		return nil, nil, err
	}
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	var cb bytes.Buffer
	for _, c := range append([]*x509.Certificate{s.Cert}, s.Chain...) {
		_ = pem.Encode(&cb, &pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})
	}
	return keyPEM, cb.Bytes(), nil
}

func parseKey(b *pem.Block) (crypto.Signer, error) {
	if k, err := x509.ParsePKCS1PrivateKey(b.Bytes); err == nil {
		return k, nil
	}
	if k, err := x509.ParseECPrivateKey(b.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
	if err != nil {
		return nil, err
	}
	sg, ok := k.(crypto.Signer)
	if !ok {
		return nil, errors.New("unsupported key type")
	}
	return sg, nil
}

// assemble finds the certificate that belongs to the key; the others are its chain.
func assemble(key crypto.Signer, certs []*x509.Certificate) (*Sealer, error) {
	if key == nil {
		return nil, errors.New("the file has no private key")
	}
	if len(certs) == 0 {
		return nil, errors.New("the file has no certificate")
	}
	pub, err := x509.MarshalPKIXPublicKey(key.Public())
	if err != nil {
		return nil, err
	}
	s := &Sealer{Key: key}
	for _, c := range certs {
		if cp, err := x509.MarshalPKIXPublicKey(c.PublicKey); err == nil && bytes.Equal(cp, pub) && s.Cert == nil {
			s.Cert = c
			continue
		}
		s.Chain = append(s.Chain, c)
	}
	if s.Cert == nil {
		return nil, errors.New("no certificate in the file matches its private key")
	}
	if time.Now().After(s.Cert.NotAfter) {
		return nil, fmt.Errorf("the certificate expired on %s", s.Cert.NotAfter.Format("2006-01-02"))
	}
	return s, nil
}

// SealCheck is what a PDF's digital signatures say.
type SealCheck struct {
	Signed bool   `json:"signed"`       // it carries at least one digital signature
	Valid  bool   `json:"valid"`        // every signature matches the bytes (nothing changed since)
	Name   string `json:"name"`         // who sealed it (the certificate's name)
	At     string `json:"at,omitempty"` // when, as the signature says
	Error  string `json:"error,omitempty"`
}

// Check reads the digital signatures in a PDF (no network, no trust list:
// it answers "was it changed after sealing", not "who is this").
func Check(pdfBytes []byte) SealCheck {
	if !bytes.Contains(pdfBytes, []byte("/ByteRange")) {
		return SealCheck{}
	}
	opts := verify.DefaultVerifyOptions()
	opts.AllowUntrustedRoots = true
	opts.RequiredEKUs = nil
	resp, err := verify.VerifyWithOptions(bytes.NewReader(pdfBytes), int64(len(pdfBytes)), opts)
	if err != nil || resp == nil {
		msg := "the signature could not be read"
		if err != nil {
			msg = err.Error()
		}
		return SealCheck{Signed: true, Error: msg}
	}
	out := SealCheck{Signed: len(resp.Signers) > 0, Valid: len(resp.Signers) > 0}
	for _, sg := range resp.Signers {
		if !sg.ValidSignature {
			out.Valid = false
		}
		if out.Name == "" {
			out.Name = sg.Name
			if len(sg.Certificates) > 0 && sg.Certificates[0].Certificate != nil {
				out.Name = firstNonEmpty(sg.Certificates[0].Certificate.Subject.CommonName, sg.Name)
			}
			if sg.SignatureTime != nil {
				out.At = sg.SignatureTime.UTC().Format(time.RFC3339)
			}
		}
	}
	if resp.Error != "" && !out.Valid {
		out.Error = resp.Error
	}
	return out
}
