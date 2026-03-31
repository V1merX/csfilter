package master

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"time"

	easyjson "github.com/mailru/easyjson"
	"go.uber.org/zap"
)

const (
	steamAPIURL = "https://api.steampowered.com/IGameServersService/GetServerList/v1/"
	csgoAppID   = 4465480
)

type masterServerClient struct {
	steamWebAPIKey string
	appID          int
	serverLimit    int
	workerLimit    int
	a2sQueryLimit  time.Duration

	httpClient *http.Client
	log        *zap.Logger
}

func NewMasterServerClient(log *zap.Logger, apiKey string) *masterServerClient {
	if apiKey == "" {
		panic("apiKey cannot be empty")
	}

	workerLimit := runtime.GOMAXPROCS(0)

	return &masterServerClient{
		steamWebAPIKey: apiKey,
		httpClient:     http.DefaultClient,
		log:            log,
		workerLimit:    workerLimit,
		a2sQueryLimit:  1 * time.Second,
	}
}

func (m *masterServerClient) WithServerLimit(limit int) *masterServerClient {
	m.serverLimit = limit
	return m
}

func (m *masterServerClient) WithWorkerLimit(limit int) *masterServerClient {
	m.workerLimit = limit
	return m
}

func (m *masterServerClient) WithA2SQueryLimit(limit time.Duration) *masterServerClient {
	m.a2sQueryLimit = limit
	return m
}

func (m *masterServerClient) WithAppID(appID int) *masterServerClient {
	m.appID = appID
	return m
}

func (m *masterServerClient) WithHTTPClient(httpClient *http.Client) *masterServerClient {
	if httpClient == nil {
		panic("httpClient is nil")
	}

	m.httpClient = httpClient
	return m
}

func (m *masterServerClient) QueryByWebAPI() ([]Server, error) {
	f := fmt.Sprintf(`\appid\%d`, m.appID)

	params := url.Values{}
	params.Set("key", m.steamWebAPIKey)
	params.Set("filter", f)
	params.Set("limit", fmt.Sprintf("%d", m.serverLimit))

	resp, err := m.httpClient.Get(steamAPIURL + "?" + params.Encode())
	if err != nil {
		return nil, fmt.Errorf("steam api request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("steam api status: %s", resp.Status)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	result := &SteamAPIResponse{}
	if err := easyjson.Unmarshal(body, result); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}

	return result.SteamServerList.Servers, nil
}

func (m *masterServerClient) GetAddressList(querier func() ([]Server, error)) (<-chan *Server, error) {
	servers, err := querier()
	if err != nil {
		return nil, err
	}

	serversCh := make(chan *Server, len(servers))
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		for _, s := range servers {
			serversCh <- &s
		}
	}()

	go func() {
		wg.Wait()
		close(serversCh)
	}()

	return serversCh, nil
}

func (m *masterServerClient) ScanServers(servers <-chan *Server) chan *Server {
	resCh := make(chan *Server, len(servers))

	var wg sync.WaitGroup
	wg.Add(m.workerLimit)
	for range m.workerLimit {
		go m.workerPool(&wg, servers, resCh)
	}

	go func() {
		wg.Wait()
		close(resCh)
	}()

	return resCh
}

func (m *masterServerClient) QueryServer(address string, req []byte) ([]byte, int, error) {
	addr, err := net.ResolveUDPAddr("udp", address)
	if err != nil {
		return nil, 0, err
	}

	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		return nil, 0, err
	}
	defer conn.Close()

	_ = conn.SetDeadline(time.Now().Add(m.a2sQueryLimit))
	if _, err := conn.Write(req); err != nil {
		return nil, 0, err
	}

	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil {
		return nil, 0, err
	}

	if n >= 9 && buf[4] == 0x41 {
		reqWithCh := append(req, buf[5:9]...)
		_ = conn.SetDeadline(time.Now().Add(m.a2sQueryLimit))
		if _, err := conn.Write(reqWithCh); err != nil {
			return nil, 0, err
		}
		n, err = conn.Read(buf)
		if err != nil {
			return nil, 0, err
		}
	}

	return buf, n, nil
}

func (m *masterServerClient) BuildC2SConnectRequest() []byte {
	req := []byte{0xFF, 0xFF, 0xFF, 0xFF, 0x6B}
	return req
}

func (m *masterServerClient) readStr(data []byte, offset *int) string {
	start := *offset
	for i := start; i < len(data); i++ {
		if data[i] == 0 {
			*offset = i + 1
			return string(data[start:i])
		}
	}
	*offset = len(data)
	return string(data[start:])
}

func (m *masterServerClient) CheckMirror(s *Server) {
	if s.IsMirror {
		m.addReason(s, "c2s connect request")
		return
	}

	if strings.TrimSpace(s.Name) == "" {
		m.addReason(s, "пустое имя сервера")
	}

	if s.MaxPlayers > 64 || s.Players > 64 {
		m.addReason(s, fmt.Sprintf("players(%d) > 64 or maxPlayers(%d) > 64", s.Players, s.MaxPlayers))
	}

	if s.MaxPlayers > 0 && s.Players > s.MaxPlayers {
		m.addReason(s, fmt.Sprintf("players(%d) > maxPlayers(%d)", s.Players, s.MaxPlayers))
	}

	suspiciousKW := []string{"mirror", "fake", "clone", "copy", "dup", "replica"}
	kwLow := strings.ToLower(s.GameType)
	for _, kw := range suspiciousKW {
		if strings.Contains(kwLow, kw) {
			m.addReason(s, fmt.Sprintf("подозрительный keyword: %q", kw))
		}
	}

	suspiciousNames := []string{"[mirror]", "[clone]", "[copy]", "[fake]", "[dup]"}
	nameLowFull := strings.ToLower(s.Name)
	for _, pat := range suspiciousNames {
		if strings.Contains(nameLowFull, pat) {
			m.addReason(s, fmt.Sprintf("паттерн %q в имени сервера", pat))
		}
	}

	if s.Version == "9.99.9.9" {
		m.addReason(s, fmt.Sprintf("invalid server version(%s)", s.Version))
	}

	if s.GameDir != "" && s.GameDir != "csgo" {
		m.addReason(s, fmt.Sprintf("folder='%s' != 'csgo'", s.GameDir))
	}

	s.IsMirror = len(s.Reasons) > 0
}

func (m *masterServerClient) addReason(s *Server, reason string) {
	s.Reasons = append(s.Reasons, reason)
}

func (m *masterServerClient) workerPool(wg *sync.WaitGroup, servers <-chan *Server, resCh chan<- *Server) {
	defer wg.Done()

	for server := range servers {
		var isMirror bool

		m.CheckMirror(server)

		if !server.IsMirror {
			_, _, err := m.QueryServer(server.Addr, m.BuildC2SConnectRequest())
			if err, ok := errors.AsType[net.Error](err); ok && err.Timeout() && m.appID == csgoAppID {
				isMirror = true
			}
		}

		server.IsMirror = isMirror

		resCh <- server
	}
}
