# a2s

Go library for querying CS:GO / CS2 game servers via Steam Web API and A2S protocol.

- Fetches server list from Steam Web API
- Queries each server directly via UDP (A2S_INFO)
- Concurrent scanning with configurable worker pool
- Mirror/fake server detection

## Installation

```bash
go get github.com/V1merX/csfilter
```

## Usage

```go
import "github.com/V1merX/csfilter/master"
```

```go
client := master.NewMasterServerClient(logger, "YOUR_STEAM_API_KEY").
    WithAppID(730).          // 730 = CS2, 4465480 = CS:GO
    WithServerLimit(500).
    WithWorkerLimit(20).
    WithA2SQueryLimit(5 * time.Second)

addrs, err := client.GetAddressList(client.QueryByWebAPI)
if err != nil {
    log.Fatal(err)
}

for server := range client.ScanServers(addrs) {
    client.CheckMirror(server)
    if server.IsMirror {
        continue
    }
    fmt.Printf("[%s] %s — %s %d/%d\n",
        server.Addr, server.Name, server.Map, server.Players, server.MaxPlayers)
}
```

## API

### `NewMasterServerClient(log, apiKey) *masterServerClient`

Creates a new client. `apiKey` — Steam Web API key ([get one here](https://steamcommunity.com/dev/apikey)).

### Builder methods

| Method | Default | Description |
|--------|---------|-------------|
| `WithAppID(int)` | — | Steam App ID (730 = CS2) |
| `WithServerLimit(int)` | — | Max servers to fetch from Steam API |
| `WithWorkerLimit(int)` | `GOMAXPROCS` | Concurrent UDP workers |
| `WithA2SQueryLimit(duration)` | `1s` | UDP query timeout per server |
| `WithHTTPClient(*http.Client)` | `http.DefaultClient` | Custom HTTP client |

### `QueryByWebAPI() ([]Server, error)`

Fetches server list from Steam Web API. Pass as argument to `GetAddressList`.

### `GetAddressList(querier) (<-chan *Server, error)`

Returns channel of servers from the querier function.

### `ScanServers(<-chan *Server) chan *Server`

Queries each server via A2S_INFO in parallel. Returns channel of results.

### `CheckMirror(*Server)`

Detects fake/mirror servers. Sets `server.IsMirror = true` and populates `server.Reasons` if suspicious.

Detection criteria:
- Players or MaxPlayers > 64
- All players are bots
- Suspicious keywords or name patterns (`[mirror]`, `[clone]`, etc.)
- Invalid game directory (not `csgo`)
- Invalid server version (`9.99.9.9`)
- No response to C2S connect request (CS:GO only)

### `Server` struct

```go
type Server struct {
    Addr       string
    Name       string
    Map        string
    GameDir    string
    Version    string
    Players    int
    MaxPlayers int
    Bots       int
    Secure     bool
    Dedicated  bool
    OS         string
    GameType   string

    IsMirror bool
    Reasons  []string
}
```

## Example

See [examples/scan_servers/main.go](examples/scan_servers/main.go).

```bash
STEAM_WEB_API_KEY=your_key go run ./examples/scan_servers
```

## Requirements

- Go 1.26.1+
- Steam Web API key
