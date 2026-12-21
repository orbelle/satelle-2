package hubtoken_test

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/orbelle/satelle/v2/hub/hubtoken"
)

// Tests of sto_3491dfaf's signed token: the keys as configured, the
// checks every app makes, the client's refresh point and the deny list.
// Every key here is a throwaway generated for the test.

const issuer = "https://web.example.test"

var t0 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func signer(t *testing.T, kid string) *hubtoken.Signer {
	t.Helper()
	s, err := hubtoken.Generate(kid)
	if err != nil {
		t.Fatal(err)
	}
	s.Issuer = issuer
	return s
}

func verifier(keys hubtoken.KeySet, deny *hubtoken.DenyList) *hubtoken.Verifier {
	return &hubtoken.Verifier{Keys: keys, Issuer: issuer, Deny: deny}
}

func person(factory string) hubtoken.Claims {
	c := hubtoken.Claims{Factory: factory, Kind: hubtoken.KindPerson, Grant: "grt_0123456789abcdef", Host: "laptop"}
	c.Subject = "bob"
	return c
}

// payload is the decoded JSON payload of a token, as any reader sees it.
func payload(t *testing.T, token string) map[string]any {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token has %d parts", len(parts))
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// A signing key and a public key list are read back as configured, in
// base64url or standard base64; malformed entries are refused.
func TestHubtokenKeysRoundTrip(t *testing.T) {
	s := signer(t, "k1")
	back, err := hubtoken.ParseSigningKey(s.Seed())
	if err != nil {
		t.Fatal(err)
	}
	if back.KID != "k1" || !back.Key.Equal(s.Key) {
		t.Fatal("ParseSigningKey(Seed()) is not the same key")
	}
	other := signer(t, "k2")
	list := s.Public().String() + ", " + other.Public().String()
	keys, err := hubtoken.ParsePublicKeys(list)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 2 || !keys["k1"].Equal(s.Key.Public()) || !keys["k2"].Equal(other.Key.Public()) {
		t.Fatalf("ParsePublicKeys: %v", keys)
	}
	if keys.String() != "k1:"+base64.RawURLEncoding.EncodeToString(keys["k1"])+",k2:"+base64.RawURLEncoding.EncodeToString(keys["k2"]) {
		t.Error("KeySet.String does not round-trip")
	}
	if got := hubtoken.KeyEntries(keys); len(got) != 2 || got[0][0] != "k1" || got[1][0] != "k2" {
		t.Errorf("KeyEntries: %v", got)
	}
	std := "k1:" + base64.StdEncoding.EncodeToString(s.Key.Public().(ed25519.PublicKey))
	if k, err := hubtoken.ParsePublicKeys(std); err != nil || !k["k1"].Equal(s.Key.Public()) {
		t.Errorf("standard base64 public key: %v", err)
	}
	if k, err := hubtoken.ParseSigningKey("k1:" + base64.StdEncoding.EncodeToString(s.Key.Seed())); err != nil || !k.Key.Equal(s.Key) {
		t.Errorf("standard base64 seed: %v", err)
	}
	if k, err := hubtoken.ParsePublicKeys(""); err != nil || len(k) != 0 {
		t.Errorf("empty list: %v %v", k, err)
	}
	for _, bad := range []string{
		"nokid", ":abc", "k1:", "k1:!!!!", "k1:" + base64.RawURLEncoding.EncodeToString([]byte("short")),
		s.Public().String() + "," + s.Public().String(),
	} {
		if _, err := hubtoken.ParsePublicKeys(bad); err == nil {
			t.Errorf("ParsePublicKeys accepted a malformed list (%d chars)", len(bad))
		}
	}
	for _, bad := range []string{"nokid", "k1:", "k1:" + base64.RawURLEncoding.EncodeToString([]byte("short"))} {
		if _, err := hubtoken.ParseSigningKey(bad); err == nil {
			t.Errorf("ParseSigningKey accepted a malformed key (%d chars)", len(bad))
		}
	}
}

// A token signed and verified: Ed25519, its kid in the header, the claims
// it was given, an expiry of at most TTL, and no role.
func TestHubtokenSignAndVerify(t *testing.T) {
	s := signer(t, "k1")
	token, exp, err := s.SignAt(person("fac_a"), hubtoken.Audience("fac_a"), t0)
	if err != nil {
		t.Fatal(err)
	}
	if !hubtoken.Looks(token) || hubtoken.Looks("sdat_"+strings.Repeat("0", 64)) {
		t.Error("Looks")
	}
	if !exp.Equal(t0.Add(hubtoken.TTL)) {
		t.Errorf("expiry %v, want %v", exp, t0.Add(hubtoken.TTL))
	}
	head, _ := base64.RawURLEncoding.DecodeString(strings.Split(token, ".")[0])
	var h map[string]any
	_ = json.Unmarshal(head, &h)
	if h["alg"] != "EdDSA" || h["kid"] != "k1" {
		t.Errorf("header %v", h)
	}
	p := payload(t, token)
	for _, k := range []string{"roles", "role"} {
		if _, ok := p[k]; ok {
			t.Errorf("payload names %q", k)
		}
	}
	c, err := verifier(s.Public(), nil).VerifyAt(token, hubtoken.Audience("fac_a"), t0.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if c.Issuer != issuer || c.Principal() != "bob" || c.Factory != "fac_a" || c.Kind != hubtoken.KindPerson ||
		c.Grant != "grt_0123456789abcdef" || c.Host != "laptop" || c.ID == "" || !c.Expires().Equal(exp) {
		t.Errorf("claims %+v", c)
	}
	// A shorter end is kept; a longer one is cut to TTL; none left refuses.
	short := person("fac_a")
	short.ExpiresAt = jwt.NewNumericDate(t0.Add(2 * time.Minute))
	if _, exp, err := s.SignAt(short, hubtoken.Audience("fac_a"), t0); err != nil || !exp.Equal(t0.Add(2*time.Minute)) {
		t.Errorf("shorter end: %v %v", exp, err)
	}
	long := person("fac_a")
	long.ExpiresAt = jwt.NewNumericDate(t0.Add(time.Hour))
	if _, exp, err := s.SignAt(long, hubtoken.Audience("fac_a"), t0); err != nil || !exp.Equal(t0.Add(hubtoken.TTL)) {
		t.Errorf("longer end: %v %v", exp, err)
	}
	past := person("fac_a")
	past.ExpiresAt = jwt.NewNumericDate(t0.Add(-time.Second))
	if _, _, err := s.SignAt(past, hubtoken.Audience("fac_a"), t0); !errors.Is(err, hubtoken.ErrExpired) {
		t.Errorf("an end already past: %v", err)
	}
	var none *hubtoken.Signer
	if _, _, err := none.Sign(person("fac_a"), hubtoken.Audience("fac_a")); !errors.Is(err, hubtoken.ErrNoSigner) {
		t.Errorf("no signer: %v", err)
	}
}

// Verify refuses a token of another issuer, another audience (factory), an
// expired one, one signed by a key it does not hold (unknown kid or a key
// differing under a known kid), another algorithm, a life beyond TTL, a
// lease naming no lease, and garbage.
func TestHubtokenVerifyRefusals(t *testing.T) {
	s := signer(t, "k1")
	v := verifier(s.Public(), nil)
	aud := hubtoken.Audience("fac_a")
	good, _, err := s.SignAt(person("fac_a"), aud, t0)
	if err != nil {
		t.Fatal(err)
	}
	at := t0.Add(time.Minute)
	if _, err := v.VerifyAt(good, aud, at); err != nil {
		t.Fatal(err)
	}
	check := func(name, token, audience string, now time.Time, want error) {
		t.Helper()
		c, err := v.VerifyAt(token, audience, now)
		if err == nil || want != nil && !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
		if c.Subject != "" {
			t.Errorf("%s: refused claims carry a subject", name)
		}
	}
	other := &hubtoken.Signer{KID: s.KID, Key: s.Key, Issuer: "https://elsewhere.example.test"}
	otherIss, _, _ := other.SignAt(person("fac_a"), aud, t0)
	check("another issuer", otherIss, aud, at, hubtoken.ErrIssuer)
	check("another factory's audience", good, hubtoken.Audience("fac_b"), at, hubtoken.ErrAudience)
	check("the MCP audience", good, hubtoken.AudienceMCP, at, hubtoken.ErrAudience)
	check("expired", good, aud, t0.Add(hubtoken.TTL+time.Minute), hubtoken.ErrExpired)
	unknown := signer(t, "k9")
	byUnknown, _, _ := unknown.SignAt(person("fac_a"), aud, t0)
	check("an unknown kid", byUnknown, aud, at, hubtoken.ErrKey)
	impostor := signer(t, "k1") // same kid, another key
	byImpostor, _, _ := impostor.SignAt(person("fac_a"), aud, t0)
	check("another key under a known kid", byImpostor, aud, at, hubtoken.ErrKey)

	// Another algorithm: HS256 keyed with the public key, and none.
	c := person("fac_a")
	c.Issuer, c.Audience = issuer, jwt.ClaimStrings{aud}
	c.IssuedAt, c.ExpiresAt = jwt.NewNumericDate(t0), jwt.NewNumericDate(t0.Add(time.Minute))
	hs := jwt.NewWithClaims(jwt.SigningMethodHS256, c)
	hs.Header["kid"] = "k1"
	hsToken, err := hs.SignedString([]byte(s.Key.Public().(ed25519.PublicKey)))
	if err != nil {
		t.Fatal(err)
	}
	check("HS256", hsToken, aud, at, nil)
	nt := jwt.NewWithClaims(jwt.SigningMethodNone, c)
	nt.Header["kid"] = "k1"
	noneToken, err := nt.SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatal(err)
	}
	check("alg none", noneToken, aud, at, nil)

	// Signed by the right key but living longer than TTL.
	long := c
	long.ExpiresAt = jwt.NewNumericDate(t0.Add(hubtoken.TTL + time.Minute))
	lt := jwt.NewWithClaims(jwt.SigningMethodEdDSA, long)
	lt.Header["kid"] = "k1"
	longToken, err := lt.SignedString(s.Key)
	if err != nil {
		t.Fatal(err)
	}
	check("a life beyond TTL", longToken, aud, at, hubtoken.ErrMalformed)
	// A lease naming no item or epoch.
	lease := hubtoken.Claims{Factory: "fac_a", Kind: hubtoken.KindLease, Grant: "grt_1"}
	lease.Subject = "claude"
	leaseToken, _, _ := s.SignAt(lease, aud, t0)
	check("a lease naming no lease", leaseToken, aud, at, hubtoken.ErrMalformed)
	check("garbage", "eyJ.garbage.x", aud, at, hubtoken.ErrMalformed)
	check("an opaque bearer", "sdat_"+strings.Repeat("a", 64), aud, at, hubtoken.ErrMalformed)
	var nilV *hubtoken.Verifier
	if _, err := nilV.Verify(good, aud); err == nil {
		t.Error("a nil verifier accepted a token")
	}
}

// A client refreshes a signed token at half its life, and never any other
// bearer; Unverified reads a token's claims for that and nothing else.
func TestHubtokenPastHalf(t *testing.T) {
	s := signer(t, "k1")
	token, _, err := s.SignAt(person("fac_a"), hubtoken.Audience("fac_a"), t0)
	if err != nil {
		t.Fatal(err)
	}
	half := hubtoken.TTL / 2
	if hubtoken.PastHalf(token, t0.Add(half-time.Second)) {
		t.Error("past half before half its life")
	}
	if !hubtoken.PastHalf(token, t0.Add(half)) || !hubtoken.PastHalf(token, t0.Add(hubtoken.TTL+time.Hour)) {
		t.Error("not past half at or after half its life")
	}
	if hubtoken.PastHalf("sdat_"+strings.Repeat("a", 64), t0.Add(time.Hour)) || hubtoken.PastHalf(strings.Repeat("a", 64), t0.Add(time.Hour)) {
		t.Error("an opaque bearer is past half")
	}
	if c, err := hubtoken.Unverified(token); err != nil || c.Principal() != "bob" || c.Factory != "fac_a" {
		t.Errorf("Unverified: %+v %v", c, err)
	}
	if _, err := hubtoken.Unverified("sdat_x"); !errors.Is(err, hubtoken.ErrMalformed) {
		t.Errorf("Unverified of an opaque bearer: %v", err)
	}
}

// A revoked grant's tokens are refused from the deny list in memory, and
// its entry is dropped TTL after the revocation, when they have expired.
func TestHubtokenDenyList(t *testing.T) {
	now := t0
	d := &hubtoken.DenyList{Now: func() time.Time { return now }}
	s := signer(t, "k1")
	v := verifier(s.Public(), d)
	aud := hubtoken.Audience("fac_a")
	token, _, _ := s.SignAt(person("fac_a"), aud, t0)
	other := person("fac_a")
	other.Grant = "grt_other"
	kept, _, _ := s.SignAt(other, aud, t0)

	d.Add("grt_0123456789abcdef", t0)
	if !d.Has("grt_0123456789abcdef") || d.Has("grt_other") || d.Has("") || d.Len() != 1 {
		t.Fatal("deny list after Add")
	}
	if _, err := v.VerifyAt(token, aud, t0.Add(time.Second)); !errors.Is(err, hubtoken.ErrDenied) {
		t.Errorf("a denied grant's token: %v", err)
	}
	if _, err := v.VerifyAt(kept, aud, t0.Add(time.Second)); err != nil {
		t.Errorf("another grant's token: %v", err)
	}
	// Ten minutes on the entry is still there, and through the verifier's
	// leeway on expiry (a token issued at the revocation is accepted up to
	// TTL plus Leeway); past them it is dropped.
	now = t0.Add(hubtoken.TTL)
	if !d.Has("grt_0123456789abcdef") {
		t.Error("entry dropped at TTL")
	}
	now = t0.Add(hubtoken.TTL + hubtoken.Leeway)
	if !d.Has("grt_0123456789abcdef") {
		t.Error("entry dropped within the leeway after TTL")
	}
	if _, err := v.VerifyAt(token, aud, now.Add(-time.Second)); !errors.Is(err, hubtoken.ErrDenied) {
		t.Errorf("a denied grant's token within the leeway after its expiry: %v, want denied", err)
	}
	now = t0.Add(hubtoken.TTL + hubtoken.Leeway + time.Second)
	if d.Has("grt_0123456789abcdef") || d.Len() != 0 {
		t.Error("entry kept past TTL plus Leeway")
	}
	// A revocation older than TTL plus Leeway is not added at all; one
	// within it is.
	d.Add("grt_old", now.Add(-hubtoken.TTL-hubtoken.Leeway-time.Second))
	if d.Len() != 0 {
		t.Error("a revocation older than TTL plus Leeway was added")
	}
	d.Add("grt_recent", now.Add(-hubtoken.TTL-time.Second))
	if !d.Has("grt_recent") {
		t.Error("a revocation within TTL plus Leeway was not added")
	}
	var none *hubtoken.DenyList
	none.Add("grt_x", now)
	// (HasAt, not Has: Has on a nil list dereferences it for its clock.)
	if none.HasAt("grt_x", now) || none.Len() != 0 {
		t.Error("a nil deny list denies")
	}
}

// Generate makes distinct keys.
func TestHubtokenGenerate(t *testing.T) {
	a, b := signer(t, "a"), signer(t, "a")
	if a.Key.Equal(b.Key) {
		t.Fatal("two generated keys are equal")
	}
}
