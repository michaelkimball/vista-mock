# vista-go-mock

A lightweight Go mock server for the VistA M health information system. Implements both the **VistaLink J2EE connector protocol** (used by KAAJEE, VEText, and other modern clients) and the **classic XWB RPC Broker protocol** (used by CAPRI, CPRS, and legacy clients). RPC responses are driven by a single YAML config file that hot-reloads without a restart.

## Ports

| Port  | Protocol            | Used by                         |
|-------|---------------------|---------------------------------|
| 9096  | VistaLink (J2EE)    | VEText, KAAJEE, VistaLink apps  |
| 19205 | XWB Broker (classic)| CAPRI, CPRS, legacy broker apps |
| 8876  | HTTP log viewer     | Browser / curl                  |

## Quick start

```bash
make build
./bin/vista-mock
```

Or with Docker Compose:

```bash
docker compose up
```

The `config/` directory is volume-mounted, so edits to `rpcs.yaml` take effect immediately without rebuilding the container.

## Log viewer

Every RPC call — from both protocols — is recorded in a ring buffer (default 500 entries).

| Endpoint          | Description                            |
|-------------------|----------------------------------------|
| `GET /log`        | HTML table (browser-friendly)          |
| `GET /log.json`   | JSON array, newest-first               |
| `DELETE /log`     | Clear the buffer                       |
| `POST /log/clear` | Clear the buffer (browser form button) |

```bash
# Most recent calls
curl localhost:8876/log.json

# Pretty-print with jq
curl -s localhost:8876/log.json | jq '.[] | {rpc: .rpc_name, params: .params, array: .array_param, response: .response}'
```

Each log entry includes: timestamp, protocol (`vistalink` or `broker`), remote address, RPC context, RPC name, string params, array params, and the response that was returned.

## Configuration reference

All responses are defined in `config/rpcs.yaml`. The file has three top-level sections.

### `settings`

```yaml
settings:
  vistalink_port: 9096
  broker_port: 19205
  log_port: 8876
  station: "500"
  log_buffer_size: 500
```

Settings are read once at startup. Changing ports requires a restart.

### `rpcs`

Keyed by `"CONTEXT/RPC NAME"`. The value is a fixture:

```yaml
rpcs:
  "OR CPRS GUI CHART/ORWPT SELECT":
    description: "Patient demographics"
    response: "PATIENT,TEST^M^2550601^..."
```

**Multi-line responses** — use a YAML block scalar (`|`). The trailing newline is included, which is correct for VistA-style responses:

```yaml
  "XUS KAAJEE WEB LOGON/XUS KAAJEE GET USER INFO":
    response: |
      10000000393
      MOCKUSER,TEST
      TEST MOCKUSER
      ...
```

> **Important:** Do not use double-quoted strings with `\n` escape sequences. The Go `yaml.v3` library does not expand `\n` in that context. Always use block scalars (`|`) for multi-line responses.

**Conditional responses** — override the default response when a specific param matches:

```yaml
  "OR CPRS GUI CHART/ORWPT DIEDON":
    response: "0"
    conditional:
      - match_param: 1    # 1-based param index
        match_value: "99999"
        response: "3260101"   # return deceased date for this DFN
```

**Special handlers** — set `handler: ddr_lister` to activate DDR LISTER dispatch (see below):

```yaml
  "CAPRI CONTEXT/DDR LISTER":
    handler: ddr_lister
```

### `ddr_fixtures`

DDR LISTER calls carry a `FILE` subscript in their array params. The mock reads `arrayParam["FILE"]` and looks up the response in `ddr_fixtures`:

```yaml
ddr_fixtures:
  "2":
    description: "PATIENT file"
    response: |
      [Data]
      12345^PATIENT,TEST^M^2550601^...

  "44":
    description: "HOSPITAL LOCATION file"
    response: |
      [Data]
      501^outpatient^500^500^Y^555-555-1234^^^1^1^323^^30
```

The key is the FileMan file number as a string. Sub-files use decimal notation: `"44.001"`, `"44.003"`, `"2.98"`, `"403.5"`, etc.

## How to add a new mock

### Standard RPC

1. Find the RPC name and context. If you're not sure, run the app against the mock and check `/log.json` — the `rpc_name` and `context` fields will show what was called.

2. Add an entry to `rpcs:` in `config/rpcs.yaml`:

```yaml
  "MY CONTEXT/MY RPC NAME":
    description: "What this RPC does"
    response: "your response string"
```

3. Save — the config watcher will reload automatically. No restart needed.

### Multi-line RPC response

```yaml
  "MY CONTEXT/MY RPC NAME":
    response: |
      line 0 value
      line 1 value
      line 2 value
```

### DDR LISTER sub-fixture (FileMan file read)

1. Ensure the context entry has `handler: ddr_lister` in `rpcs:`. Most contexts already do.

2. Add the file fixture under `ddr_fixtures:`:

```yaml
ddr_fixtures:
  "123":
    description: "MY FILE"
    response: |
      [Data]
      <IEN>^<field1>^<field2>^...
```

The field order matches the `FIELDS` param the Java code passes to DDR LISTER, not the canonical file field order. Check the Java query (or the mock log's `array_param` for `FIELDS=...`) to get the piece positions right.

### Conditional response by param value

```yaml
  "MY CONTEXT/MY RPC NAME":
    response: "default response"
    conditional:
      - match_param: 1       # which string param (1-based)
        match_value: "12345" # if it equals this...
        response: "override response"
```

If the conditional matches, the override is returned. Otherwise the default `response` is used.

## Protocol notes

### Context lookup

When clients use the **VistaLink proprietary binary format** (all RPCs after KAAJEE authentication), the RPC context is encrypted on the wire and the mock cannot decrypt it. The mock falls back to a **name-only suffix match**: a call for `XUS KAAJEE GET USER INFO` with an empty context will match the entry `"XUS KAAJEE WEB LOGON/XUS KAAJEE GET USER INFO"`. If two fixtures have the same RPC name under different contexts, the match is non-deterministic — use distinct RPC names or accept the ambiguity.

### FM date format

FileMan dates are stored as `YYYMMDD.HHMMSS` where YYY = year − 1700. Today (April 2, 2026) is `3260402`. Responses that contain FM dates must use this format. The integer part must be exactly 7 digits or `FMDateUtils.fmDateTimeToDate()` returns null.

### VistaLink handshake

VistaLink clients perform a 3-step XML handshake before sending RPCs:
1. `initializeSocket` — mock replies with rate/mJob/timeout
2. `AV.SetupAndIntroText` — mock replies with server name and intro text
3. `AV.Logon` — mock accepts any credentials and replies with success

After step 3, all RPC calls arrive in XOB proprietary binary format (not XML).

### XWB Broker handshake

Classic broker clients perform:
1. `TCPConnect` — mock sends `accept`
2. `XUS SIGNON SETUP` — mock sends `0`
3. `XUS AV CODE` — mock accepts any credentials, sends `1`
4. `XWB CREATE CONTEXT` — mock records context, sends `1`

After step 4, RPCs are dispatched normally against `rpcs.yaml`.

## Project structure

```
main.go                  — starts all three servers
config/rpcs.yaml         — all fixture responses (hot-reloaded)
internal/
  config/
    config.go            — YAML loader, Registry.Resolve()
    watcher.go           — inotify-based hot-reload
  vistalink/
    server.go            — TCP listener, accepts connections
    session.go           — per-connection state machine (XML handshake + RPC dispatch)
    framing.go           — EOT-delimited read/write
    xml.go               — XML message builders for the handshake phase
    proprietary.go       — XOB binary RPC frame parser
  broker/
    server.go            — TCP listener for XWB broker connections
    session.go           — XWB session state machine
    framing.go           — XWB packet read/write
  logserver/
    server.go            — HTTP endpoints: /log, /log.json, /log/clear
  shared/
    log.go               — thread-safe ring buffer for RPC events
```
