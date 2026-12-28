package contractspec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// Fetcher reads a deployed contract's WASM bytes from a Soroban RPC endpoint.
type Fetcher struct {
	RPCURL string
	HTTP   *http.Client
}

// NewFetcher returns a Fetcher with a bounded HTTP timeout.
func NewFetcher(rpcURL string) *Fetcher {
	return &Fetcher{RPCURL: rpcURL, HTTP: &http.Client{Timeout: 30 * time.Second}}
}

type rpcEntry struct {
	XDR string `json:"xdr"`
}

type rpcEntriesResult struct {
	Entries []rpcEntry `json:"entries"`
}

type rpcResponse struct {
	Result *rpcEntriesResult `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// WasmForContract returns the WASM bytes of the contract's executable.
// Contracts that are not WASM (for example the Stellar Asset Contract) return an error.
func (f *Fetcher) WasmForContract(ctx context.Context, contractID string) ([]byte, error) {
	raw, err := strkey.Decode(strkey.VersionByteContract, contractID)
	if err != nil {
		return nil, fmt.Errorf("decode contract id: %w", err)
	}
	var hash xdr.Hash
	copy(hash[:], raw)
	cid := xdr.ContractId(hash)

	instanceKey := xdr.LedgerKey{
		Type: xdr.LedgerEntryTypeContractData,
		ContractData: &xdr.LedgerKeyContractData{
			Contract:   xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &cid},
			Key:        xdr.ScVal{Type: xdr.ScValTypeScvLedgerKeyContractInstance},
			Durability: xdr.ContractDataDurabilityPersistent,
		},
	}
	instanceData, err := f.entry(ctx, instanceKey)
	if err != nil {
		return nil, fmt.Errorf("contract instance: %w", err)
	}
	if instanceData.ContractData == nil || instanceData.ContractData.Val.Instance == nil {
		return nil, errors.New("contract instance entry has no instance")
	}
	exec := instanceData.ContractData.Val.Instance.Executable
	if exec.Type != xdr.ContractExecutableTypeContractExecutableWasm || exec.WasmHash == nil {
		return nil, fmt.Errorf("contract executable is %s, not WASM", exec.Type.String())
	}

	codeKey := xdr.LedgerKey{
		Type:         xdr.LedgerEntryTypeContractCode,
		ContractCode: &xdr.LedgerKeyContractCode{Hash: *exec.WasmHash},
	}
	codeData, err := f.entry(ctx, codeKey)
	if err != nil {
		return nil, fmt.Errorf("contract code: %w", err)
	}
	if codeData.ContractCode == nil {
		return nil, errors.New("contract code entry missing")
	}
	return codeData.ContractCode.Code, nil
}

func (f *Fetcher) entry(ctx context.Context, key xdr.LedgerKey) (xdr.LedgerEntryData, error) {
	keyXDR, err := xdr.MarshalBase64(key)
	if err != nil {
		return xdr.LedgerEntryData{}, err
	}
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "getLedgerEntries",
		"params":  map[string]any{"keys": []string{keyXDR}},
	})
	if err != nil {
		return xdr.LedgerEntryData{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.RPCURL, bytes.NewReader(body))
	if err != nil {
		return xdr.LedgerEntryData{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "atlas-analysis/1.0")
	resp, err := f.HTTP.Do(req)
	if err != nil {
		return xdr.LedgerEntryData{}, err
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return xdr.LedgerEntryData{}, err
	}
	var parsed rpcResponse
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return xdr.LedgerEntryData{}, fmt.Errorf("rpc response (HTTP %d): %w", resp.StatusCode, err)
	}
	if parsed.Error != nil {
		return xdr.LedgerEntryData{}, fmt.Errorf("rpc error %d: %s", parsed.Error.Code, parsed.Error.Message)
	}
	if parsed.Result == nil || len(parsed.Result.Entries) == 0 {
		return xdr.LedgerEntryData{}, errors.New("ledger entry not found")
	}
	var data xdr.LedgerEntryData
	if err := xdr.SafeUnmarshalBase64(parsed.Result.Entries[0].XDR, &data); err != nil {
		return xdr.LedgerEntryData{}, fmt.Errorf("decode ledger entry: %w", err)
	}
	return data, nil
}
