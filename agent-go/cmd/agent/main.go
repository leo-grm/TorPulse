package main

//run DEBUG : go run ./cmd/agent --demo --portal-url http://127.0.0.1:8080/api/v1/push --token dev --name DemoRelay

// choix : viser Tor relay : MetricsPort-only par défaut, et de garder ControlPort comme option (ou étape v2)
// empalcements des sockets : sudo ls -la /run/tor /var/run/tor /run/tor-instances /var/run/tor-instances 2>/dev/null


import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	mrand "math/rand"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

type Payload struct {
	Schema       int   `json:"schema"`
	SentAtUnixMs int64 `json:"sent_at_unix_ms"`

	Relay struct {
		RelayID string `json:"relay_id"`
		Name    string `json:"name,omitempty"`
	} `json:"relay"`

	Tor struct {
		Version            string  `json:"version,omitempty"`
		UptimeSec          int     `json:"uptime_sec,omitempty"`
		BytesReadTotal     int64   `json:"bytes_read_total,omitempty"`
		BytesWrittenTotal  int64   `json:"bytes_written_total,omitempty"`
		BpsReadInstant     float64 `json:"bps_read_instant,omitempty"`
		BpsWrittenInstant  float64 `json:"bps_written_instant,omitempty"`
		ConnsOpenedTotal   int     `json:"conns_opened_total,omitempty"`
	} `json:"tor"`
}

type Config struct {
	PortalURL   string
	Token       string
	Interval    time.Duration

	RelayID     string
	RelayName   string

	ControlAddr string // tcp, e.g. 127.0.0.1:9051
	ControlUnix string // unix socket path
	CookieFile  string // control_auth_cookie path
	Password    string // optional

	MetricsURL  string // e.g. http://127.0.0.1:9035/metrics

	Demo        bool
}

func main() {
	cfg := Config{}
	flag.StringVar(&cfg.PortalURL, "portal-url", "http://127.0.0.1:8080/api/v1/push", "Portal push URL")
	flag.StringVar(&cfg.Token, "token", "dev", "Bearer token")
	flag.DurationVar(&cfg.Interval, "interval", 10*time.Second, "Push interval")

	flag.StringVar(&cfg.RelayID, "relay-id", "", "Relay ID (optional; if empty will try to fetch Tor fingerprint)")
	flag.StringVar(&cfg.RelayName, "name", "", "Relay name (optional)")

	flag.StringVar(&cfg.ControlAddr, "control-addr", "127.0.0.1:9051", "Tor ControlPort TCP address")
	flag.StringVar(&cfg.ControlUnix, "control-unix", "", "Tor ControlPort unix socket path (if set, overrides control-addr)")
	flag.StringVar(&cfg.CookieFile, "control-cookie", "", "Path to Tor control_auth_cookie (CookieAuthentication)")
	flag.StringVar(&cfg.Password, "control-pass", "", "Tor control password (if using HashedControlPassword)")

	flag.StringVar(&cfg.MetricsURL, "metrics-url", "http://127.0.0.1:9035/metrics", "Tor MetricsPort URL")

	flag.BoolVar(&cfg.Demo, "demo", false, "Send demo metrics (no Tor relay needed)")
	flag.Parse()

	if cfg.PortalURL == "" || cfg.Token == "" {
		fmt.Println("portal-url and token are required")
		os.Exit(2)
	}

	client := &http.Client{Timeout: 10 * time.Second}

	// state for bps delta
	var (
		prevRead   int64
		prevWritten int64
		prevTime   time.Time
		havePrev   bool
	)

	// demo seed
	mrand.Seed(time.Now().UnixNano())

	// BLOC DEMO
	demoRelayID := cfg.RelayID
	if cfg.Demo && demoRelayID == "" {
    	demoRelayID = "DEMO-666"
	}
	demoStart := time.Now()

	var demoReadTot int64
	var demoWrtTot int64
	// FIN BLOC DEMO

	for {
		start := time.Now()

		relayID := cfg.RelayID
		relayName := cfg.RelayName

		var (
			version string
			uptime  int
			readTot int64
			wrtTot  int64
			conns   int
			errTor  error
		)

		

		if cfg.Demo {
			relayID = demoRelayID
			if relayName == "" {
				relayName = "DemoRelay"
			}
		
			version = "demo"
			uptime = int(time.Since(demoStart).Seconds())
		
			// Débit simulé (B/s)
			inBpsSim := 200_000 + mrand.Intn(200_000)   // 200–400 KB/s
			outBpsSim := 300_000 + mrand.Intn(200_000)  // 300–1000 KB/s
		
			// Convertit en "bytes total" cumulés sur la durée de l’intervalle
			dt := cfg.Interval.Seconds()
			demoReadTot += int64(float64(inBpsSim) * dt)
			demoWrtTot += int64(float64(outBpsSim) * dt)
		
			readTot = demoReadTot
			wrtTot = demoWrtTot
		
			// Connexions (juste une gauge)
			conns = 500 + mrand.Intn(350)

		} else {
			// 1) ControlPort: fingerprint/version/uptime/traffic
			relayID, relayName, version, uptime, readTot, wrtTot, errTor = fetchFromControlPort(cfg, relayID, relayName)
			if errTor != nil {
				fmt.Println("controlport error:", errTor)
			}

			// 2) MetricsPort: total OR opened connections
			c, err := fetchOpenedOrConnections(cfg.MetricsURL)
			if err != nil {
				fmt.Println("metricsport error:", err)
			} else {
				conns = c
			}
		}

		// compute instantaneous bps from totals
		var bpsRead, bpsWritten float64
		now := time.Now()
		if havePrev {
			dt := now.Sub(prevTime).Seconds()
			if dt > 0.5 { // avoid weird tiny dt
				bpsRead = float64(readTot-prevRead) / dt
				bpsWritten = float64(wrtTot-prevWritten) / dt
				if bpsRead < 0 { bpsRead = 0 }
				if bpsWritten < 0 { bpsWritten = 0 }
			}
		}
		prevRead, prevWritten, prevTime, havePrev = readTot, wrtTot, now, true

		// build payload (minimal)
		p := Payload{
			Schema:       1,
			SentAtUnixMs: time.Now().UnixMilli(),
		}
		p.Relay.RelayID = relayID
		p.Relay.Name = relayName

		p.Tor.Version = version
		p.Tor.UptimeSec = uptime
		p.Tor.BytesReadTotal = readTot
		p.Tor.BytesWrittenTotal = wrtTot
		p.Tor.BpsReadInstant = round2(bpsRead)
		p.Tor.BpsWrittenInstant = round2(bpsWritten)
		p.Tor.ConnsOpenedTotal = conns

		if err := push(client, cfg.PortalURL, cfg.Token, p); err != nil {
			fmt.Println("push error:", err)
		} else {
			fmt.Printf("pushed relay=%s bps_out=%.1f conns=%d\n", relayID, p.Tor.BpsWrittenInstant, conns)
		}

		// sleep until next interval
		elapsed := time.Since(start)
		if elapsed < cfg.Interval {
			time.Sleep(cfg.Interval - elapsed)
		}
	}

	fmt.Println("end main", time.Now().Format(time.RFC3339))

}

func push(client *http.Client, url, token string, p Payload) error {
	body, _ := json.Marshal(p)
	req, _ := http.NewRequest("POST", url, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("http %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}	
	
	fmt.Println("pushed/end loop push", time.Now().Format(time.RFC3339))

	return nil

}

/* ---------------- ControlPort (CookieAuth or password) ---------------- */

func fetchFromControlPort(cfg Config, relayID, relayName string) (string, string, string, int, int64, int64, error) {
	conn, err := dialControl(cfg)
	if err != nil {
		return relayID, relayName, "", 0, 0, 0, err
	}
	defer conn.Close()

	// fix potentiel: timeout global pour éviter tout blocage
    _ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	r := bufio.NewReader(conn)

	// Read initial "250 OK" banner (or ignore if not present)
	//_, _ = readUntilOK(r) // REMOVED CAR BUG : PAS DE LANCEMENT DE LAPPLI EN CONDITIONS REELLES !!!!

	// Authenticate
	if cfg.Password != "" {
		if err := ctrlCmdOK(conn, r, fmt.Sprintf("AUTHENTICATE \"%s\"", escapeQuotes(cfg.Password))); err != nil {
			return relayID, relayName, "", 0, 0, 0, err
		}
	} else if cfg.CookieFile != "" {
		cookie, err := os.ReadFile(cfg.CookieFile)
		if err != nil {
			return relayID, relayName, "", 0, 0, 0, fmt.Errorf("read cookie: %w", err)
		}
		hexCookie := strings.ToUpper(hex.EncodeToString(cookie))
		if err := ctrlCmdOK(conn, r, "AUTHENTICATE "+hexCookie); err != nil {
			return relayID, relayName, "", 0, 0, 0, err
		}
	} else {
		// last resort (only works if authentication disabled)
		if err := ctrlCmdOK(conn, r, "AUTHENTICATE"); err != nil {
			return relayID, relayName, "", 0, 0, 0, fmt.Errorf("no auth method worked; set --control-cookie or --control-pass: %w", err)
		}
	}

	// Fetch minimal info
	info, err := getInfo(conn, r, []string{
		"fingerprint",
		"version",
		"uptime",
		"traffic/read",
		"traffic/written",
	})
	if err != nil {
		return relayID, relayName, "", 0, 0, 0, err
	}

	// fingerprint as relay_id if not provided
	if relayID == "" {
		if fp := strings.TrimSpace(info["fingerprint"]); fp != "" {
			relayID = fp
		} else {
			relayID = "UNKNOWN-" + randHex(6)
		}
	}
	if relayName == "" {
		relayName = relayID
	}

	version := strings.TrimSpace(info["version"])
	uptime := atoiSafe(info["uptime"])
	readTot := atoi64Safe(info["traffic/read"])
	wrtTot := atoi64Safe(info["traffic/written"])

	// Quit nicely (optional)
	_ = ctrlCmdOK(conn, r, "QUIT")

	return relayID, relayName, version, uptime, readTot, wrtTot, nil
}

func dialControl(cfg Config) (net.Conn, error) {
	if cfg.ControlUnix != "" {
		return net.DialTimeout("unix", cfg.ControlUnix, 3*time.Second)
	}
	return net.DialTimeout("tcp", cfg.ControlAddr, 3*time.Second)
}

func ctrlCmdOK(conn net.Conn, r *bufio.Reader, cmd string) error {
	_, err := fmt.Fprintf(conn, "%s\r\n", cmd)
	if err != nil {
		return err
	}
	lines, err := readUntilOK(r)
	if err != nil {
		return err
	}
	// if got a 5xx error, readUntilOK returns error already; still keep small guard:
	for _, ln := range lines {
		if strings.HasPrefix(ln, "5") || strings.HasPrefix(ln, "4") {
			return fmt.Errorf("control error: %s", ln)
		}
	}
	return nil
}

func getInfo(conn net.Conn, r *bufio.Reader, keys []string) (map[string]string, error) {
	cmd := "GETINFO " + strings.Join(keys, " ")
	_, err := fmt.Fprintf(conn, "%s\r\n", cmd)
	if err != nil {
		return nil, err
	}
	lines, err := readUntilOK(r)
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	for _, ln := range lines {
		// 250-key=value  OR  250 key=value
		if strings.HasPrefix(ln, "250-") {
			kv := strings.TrimPrefix(ln, "250-")
			if i := strings.Index(kv, "="); i > 0 {
				m[kv[:i]] = kv[i+1:]
			}
		} else if strings.HasPrefix(ln, "250 ") {
			kv := strings.TrimPrefix(ln, "250 ")
			if kv == "OK" {
				continue
			}
			if i := strings.Index(kv, "="); i > 0 {
				m[kv[:i]] = kv[i+1:]
			}
		} else if strings.HasPrefix(ln, "552") || strings.HasPrefix(ln, "551") {
			return nil, fmt.Errorf("GETINFO failed: %s", ln)
		}
	}
	return m, nil
}

// Read lines until "250 OK" OR an error line like 5xx.
// Returns all lines read (including 250-... lines).
func readUntilOK(r *bufio.Reader) ([]string, error) {
	var out []string
	for {
		ln, err := r.ReadString('\n')
		if err != nil {
			return out, err
		}
		ln = strings.TrimRight(ln, "\r\n")
		if ln == "" {
			continue
		}
		out = append(out, ln)

		// success terminator
		if ln == "250 OK" {
			return out, nil
		}
		// errors
		if strings.HasPrefix(ln, "5") || strings.HasPrefix(ln, "4") {
			// Many Tor errors are single-line 5xx
			return out, fmt.Errorf("control error: %s", ln)
		}
	}
}

func escapeQuotes(s string) string {
	return strings.ReplaceAll(s, `"`, `\"`)
}

/* ---------------- MetricsPort parsing (connections only) ---------------- */

func fetchOpenedOrConnections(metricsURL string) (int, error) {
	req, _ := http.NewRequest("GET", metricsURL, nil)
	c := &http.Client{Timeout: 5 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return 0, fmt.Errorf("metrics http %d", resp.StatusCode)
	}

	// We sum:
	// tor_relay_connections{type="OR",state="opened",...} <value>
	// (ignore other types/states)
	sc := bufio.NewScanner(resp.Body)
	total := 0.0

	for sc.Scan() {
		line := sc.Text()
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		if !strings.HasPrefix(line, "tor_relay_connections{") {
			continue
		}
		// split "name{labels} value"
		parts := strings.SplitN(line, " ", 2)
		if len(parts) != 2 {
			continue
		}
		left := parts[0]
		valStr := strings.TrimSpace(parts[1])

		labelsStart := strings.Index(left, "{")
		labelsEnd := strings.LastIndex(left, "}")
		if labelsStart < 0 || labelsEnd < 0 || labelsEnd <= labelsStart {
			continue
		}
		labels := left[labelsStart+1 : labelsEnd]

		// Minimal label checks (string contains is enough here)
		if !strings.Contains(labels, `type="OR"`) {
			continue
		}
		if !strings.Contains(labels, `state="opened"`) {
			continue
		}

		v, err := strconv.ParseFloat(valStr, 64)
		if err != nil {
			continue
		}
		total += v
	}

	if err := sc.Err(); err != nil {
		return 0, err
	}
	return int(math.Round(total)), nil
}

/* ---------------- Helpers ---------------- */

func atoiSafe(s string) int {
	s = strings.TrimSpace(s)
	i, _ := strconv.Atoi(s)
	return i
}

func atoi64Safe(s string) int64 {
	s = strings.TrimSpace(s)
	i, _ := strconv.ParseInt(s, 10, 64)
	return i
}

func randHex(nbytes int) string {
	b := make([]byte, nbytes)
	_, _ = rand.Read(b)
	return strings.ToUpper(hex.EncodeToString(b))
}

func round2(x float64) float64 {
	return math.Round(x*100) / 100
}
