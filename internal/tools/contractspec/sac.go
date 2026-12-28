package contractspec

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// Network passphrases of the public networks.
const (
	MainnetPassphrase = "Public Global Stellar Network ; September 2015"
	TestnetPassphrase = "Test SDF Network ; September 2015"
)

// SACContractID returns the deterministic contract ID of the Stellar Asset Contract
// for an asset written as "native" or "CODE:ISSUER", on the network identified by
// passphrase. A contract emitting events for such an asset is a Stellar Asset
// Contract when its ID equals this value. The check uses only the asset and the
// network, not the ledger, so it also works for contracts whose instance entry
// cannot be read from RPC.
func SACContractID(passphrase, asset string) (string, error) {
	var xa xdr.Asset
	if asset == "native" {
		xa = xdr.Asset{Type: xdr.AssetTypeAssetTypeNative}
	} else {
		code, issuer, ok := strings.Cut(asset, ":")
		if !ok || code == "" || issuer == "" {
			return "", fmt.Errorf("asset must be native or CODE:ISSUER, got %q", asset)
		}
		var err error
		xa, err = creditAsset(code, issuer)
		if err != nil {
			return "", err
		}
	}

	networkID := sha256.Sum256([]byte(passphrase))
	preimage := xdr.HashIdPreimage{
		Type: xdr.EnvelopeTypeEnvelopeTypeContractId,
		ContractId: &xdr.HashIdPreimageContractId{
			NetworkId: xdr.Hash(networkID),
			ContractIdPreimage: xdr.ContractIdPreimage{
				Type:      xdr.ContractIdPreimageTypeContractIdPreimageFromAsset,
				FromAsset: &xa,
			},
		},
	}
	raw, err := preimage.MarshalBinary()
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(raw)
	return strkey.Encode(strkey.VersionByteContract, digest[:])
}

func creditAsset(code, issuer string) (xdr.Asset, error) {
	rawIssuer, err := strkey.Decode(strkey.VersionByteAccountID, issuer)
	if err != nil {
		return xdr.Asset{}, fmt.Errorf("decode issuer: %w", err)
	}
	var key xdr.Uint256
	copy(key[:], rawIssuer)
	accountID := xdr.AccountId(xdr.PublicKey{Type: xdr.PublicKeyTypePublicKeyTypeEd25519, Ed25519: &key})

	switch {
	case len(code) >= 1 && len(code) <= 4:
		var c xdr.AssetCode4
		copy(c[:], code)
		return xdr.Asset{Type: xdr.AssetTypeAssetTypeCreditAlphanum4,
			AlphaNum4: &xdr.AlphaNum4{AssetCode: c, Issuer: accountID}}, nil
	case len(code) >= 5 && len(code) <= 12:
		var c xdr.AssetCode12
		copy(c[:], code)
		return xdr.Asset{Type: xdr.AssetTypeAssetTypeCreditAlphanum12,
			AlphaNum12: &xdr.AlphaNum12{AssetCode: c, Issuer: accountID}}, nil
	}
	return xdr.Asset{}, fmt.Errorf("asset code length %d out of range", len(code))
}
