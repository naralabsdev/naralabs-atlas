# SEP-0048-aligned event schema format (NaraLabs Atlas registry)

This document describes the **event schema body** stored in the NaraLabs Atlas schema registry (`event_schemas.schema_body` in Postgres). It operationalizes [SEP-0048 Contract Interface Specification](https://github.com/stellar/stellar-protocol/blob/master/core/sep-0048.md) event definitions for Soroban contracts.

## Scope (Deliverable 1)

The registry supports **publish**, **list**, and **retrieve** by:

| Key | HTTP API |
| --- | --- |
| Network | Query `network` (default from server `NETWORK` env) |
| Contract ID | Path `/v1/schemas/{contract_id}` or publish body `contractId` |
| Event name | Path `/v1/schemas/{contract_id}/{event_name}` |
| Schema version | Query `?version=` on get; auto-increment on publish |

OpenAPI: run `./bin/atlas server` and open `/docs`, or export with `./bin/atlas openapi`.

## Schema body JSON shape

Each published row is one **event type** on one **contract** and **network**. The body is JSON with:

| Field | Required | Description |
| --- | --- | --- |
| `name` | Yes | Event name; must match `eventName` in `POST /v1/schemas` |
| `args` | One of `args` / `params` | SEP-0048-style positional arguments |
| `params` | One of `args` / `params` | NaraLabs extended form with `location` (`topic`, `data`, …) |
| `prefix_topics` | Recommended | Symbol topics that identify the event before decoding fields |
| `data_format` | Optional | `single_value`, `map`, or `vec` when payload is compound ScVal data |
| `vec_index` | Optional on `params` | When `data_format` is `vec`, index into the data vec (0-based) |

### Minimal SEP-0048-style example (`args`)

```json
{
  "name": "transfer",
  "args": [
    { "name": "from", "type": "address" },
    { "name": "to", "type": "address" },
    { "name": "amount", "type": "i128" }
  ]
}
```

### Recommended Soroban example (`prefix_topics` + `params`)

Most contracts emit a **topic prefix** (symbols) plus typed data. NaraLabs accepts:

```json
{
  "name": "counter_incremented",
  "prefix_topics": ["cntr", "incr"],
  "data_format": "single_value",
  "params": [
    { "name": "count", "type": "u32", "location": "data" }
  ]
}
```

### Supported scalar types (non-exhaustive)

`u32`, `u64`, `i128`, `address`, `symbol`, `string`, `bool`, and other ScVal types used in Soroban events.

Validation is implemented in `internal/module/registry/service/validate.go`.

## Authoring YAML (CLI)

Developers typically author **`naralabs.schema.yaml`** and publish with `@naralabs/cli`:

```bash
naralabs init my-contract
# edit naralabs.schema.yaml
naralabs registry publish
```

See `testdata/registry/samples/sample-counter.naralabs.schema.yaml` and `naralabs-cli` README.

## Sample contract catalog (Instawards fixtures)

Committed samples for reviewers and tests:

| Path | Contents |
| --- | --- |
| `testdata/registry/samples/manifest.json` | **Exported from production** (`publishedContracts`: run `GET /v1/schemas/summary`) |
| `testdata/registry/samples/schemas/*.json` | Per-event schema bodies |
| `testdata/registry/samples/sample-counter.naralabs.schema.yaml` | Multi-event YAML example |

Acceptance test: `TestDeliverable1_RegistrySampleCatalog` in `internal/module/registry/service/schema_registry_sow_test.go`.

## Provenance of registry schemas (checked 2026-12-28)

Not every published schema is declared by the contract itself. The table shows where each one comes from. "Declared" means the event is in the contract's `contractspecv0` custom section (SEP-0048 spec), read with `cmd/contractspec`. "Observed" means the event was seen on-chain but is not declared in the spec. "Standard" means the contract is a Stellar Asset Contract (SAC), so the schema follows the protocol event shapes (CAP-46-06 / SEP-41) and the contract has no WASM.

| Contract (testnet) | Event in registry | Provenance | Notes |
| --- | --- | --- | --- |
| CB25X5ISYYR5MDGQPWUOMSFAW27MAZWZN34A32J22I4TBCBXV3YEPSAY | `cancel_order`, `create_order`, `open_fill` | Declared | Spec prefixes match. The spec declares 17 events in total, of which 3 are registered. Its `CreateOrder` could not be extracted (UDT param). No live events are in the RPC retention window, so field layout is not checked against live data. |
| CB3IUO2Y5NFH7LDX5EOLA63WO7QSYJSOBMMZESLBC62DEPNQJPOYDULC | `price` | Declared | Spec `PriceFetch` has prefix `price`. The spec declares 7 events in total, of which 1 is registered. |
| CAYPAQDKNWMHRATKU5DQ327VDHVRSIVK7UGVWT2A5SUZCUFTLUHXH2JA | `filled`, `rested`, `settled` | Observed | Spec declares 0 events. About 894,000 stored events. |
| CAMHFJ32KHIJJIKCE35SRL37JES4QAWLFVLEAYCWVJGP2NZHU47F56F4 | `settled` | Observed | Spec declares 0 events. 17 stored events (ledgers 6311528 to 6358801). |
| CBMLLYBHACT3Y26TOITJZB4KKAOHZPE7FMA27IQGLERESUTO5WJUOVE6 | `exposure_synced` | Observed | Spec declares 0 events. About 6,500 stored events. |
| CBSWA5P75NGV2LP5KOY7A7LOAX2CENI5OYBSJ5IVLHENKQJF2I3ZBSYE | `exposure_synced` | Observed | Spec declares 0 events. About 45,000 stored events. An earlier check also saw `loss_received` and `pnl_settled` on-chain; those are not in the registry. |
| CBTBKYT3OMI4LOUX3UGOZTQSGFAABHHNVRVVGI4SSX3WWNHAIGQAE6TC | `oracle_updated` | Unsupported | Spec declares 0 events, no stored events, and no events in the RPC retention window. The name has not been seen on-chain. The schema was deleted from the local testnet registry on 2026-12-28. |
| SAC contracts (about 5,200 on mainnet, and the testnet SAC samples) | `transfer`, `mint`, `burn`, `clawback`, `approve`, `set_authorized` | Standard | Derived from the asset; the contract ID is checked against the asset, see `cmd/sacschemas`. |

Consequence: claims that the registry is "SEP-0048-aligned" are true for the declared rows and the SAC rows. For the observed rows, the claim is that the shape matches what was seen on-chain, not that the contract declares it.

## API operations (demonstration)

### Publish (publish token)

```http
POST /v1/schemas
Authorization: Bearer nl_live_…
Content-Type: application/json

{
  "contractId": "CBGROPHYFCL5FNTNJF6HXVJEWPLOMHZJ3MNISPTB2JHXLGKQMO2MCWK4",
  "network": "testnet",
  "eventName": "counter_incremented",
  "schemaBody": { "...": "see testdata/registry/samples/schemas/counter_incremented.json" },
  "author": "NaraLabs"
}
```

### List

```http
GET /v1/schemas?network=testnet&limit=50&offset=0
GET /v1/schemas/contracts?network=testnet
```

### Retrieve

```http
GET /v1/schemas/{contract_id}
GET /v1/schemas/{contract_id}/{event_name}
GET /v1/schemas/{contract_id}/{event_name}/versions
GET /v1/schemas/events/{id}
```

### Live completion check (deployed registry)

```http
GET /v1/schemas/summary?network=testnet
```

SOW targets: `publishedContracts >= 5`, `eventSchemas >= 10` on the demo environment.

## Related code

| Component | Location |
| --- | --- |
| Registry service | `internal/module/registry/service/schema_service.go` |
| HTTP handlers | `internal/module/registry/handler/schema_handler.go` |
| Routes | `internal/module/registry/routes/routes.go` |
| Postgres migration | `db/migrations/postgres/004_event_schemas.up.sql` |
