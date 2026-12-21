package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	FlyMetricsURL     = "https://api.fly.io/prometheus/{org}"
	SharedCPUBaseline = 1.0 / 16
	flyCPUUnit        = 100
)

type FlyConfig struct {
	App      string
	Org      string
	Token    string
	Endpoint string
	Baseline float64
	Settle   time.Duration
}

type FlyCPU struct {
	App         string
	Baseline    float64
	Utilisation float64
	Steal       float64
	Balance     float64
	HasBalance  bool
}

func (c FlyCPU) BalanceText() string {
	if !c.HasBalance {
		return "not reported"
	}
	return strconv.FormatFloat(c.Balance, 'f', 1, 64)
}

func (f FlyConfig) queries(window time.Duration) (utilisation, steal, balance string) {
	app := strconv.Quote(f.App)
	r := fmt.Sprintf("%ds", max(int(math.Round(window.Seconds())), 60))
	cpus := fmt.Sprintf(`count(count by (instance, cpu_id) (fly_instance_cpu{app=%s}))`, app)
	utilisation = fmt.Sprintf(`sum(rate(fly_instance_cpu{app=%s,mode!~"idle|steal"}[%s])) / %d / %s`, app, r, flyCPUUnit, cpus)
	steal = fmt.Sprintf(`sum(rate(fly_instance_cpu{app=%s,mode="steal"}[%s])) / %d / %s`, app, r, flyCPUUnit, cpus)
	balance = fmt.Sprintf(`min(min_over_time(fly_instance_cpu_balance{app=%s}[%s]))`, app, r)
	return
}

func (f FlyConfig) Read(ctx context.Context, from, to time.Time) (FlyCPU, error) {
	cpu := FlyCPU{App: f.App, Baseline: f.Baseline}
	u, s, b := f.queries(to.Sub(from))
	var err error
	var ok bool
	if cpu.Utilisation, ok, err = f.query(ctx, u, to); err != nil {
		return cpu, err
	} else if !ok {
		return cpu, fmt.Errorf("Fly reported no CPU for app %s over the run", f.App)
	}
	if cpu.Steal, _, err = f.query(ctx, s, to); err != nil {
		return cpu, err
	}
	if cpu.Balance, cpu.HasBalance, err = f.query(ctx, b, to); err != nil {
		return cpu, err
	}
	return cpu, nil
}

type promReply struct {
	Status string `json:"status"`
	Error  string `json:"error"`
	Data   struct {
		Result []struct {
			Value [2]json.RawMessage `json:"value"`
		} `json:"result"`
	} `json:"data"`
}

func (f FlyConfig) query(ctx context.Context, q string, at time.Time) (float64, bool, error) {
	base := strings.ReplaceAll(strings.TrimRight(f.Endpoint, "/"), "{org}", url.PathEscape(f.Org))
	v := url.Values{"query": {q}, "time": {strconv.FormatInt(at.Unix(), 10)}}
	req, err := http.NewRequestWithContext(ctx, "GET", base+"/api/v1/query?"+v.Encode(), nil)
	if err != nil {
		return 0, false, err
	}
	if strings.HasPrefix(f.Token, "FlyV1 ") {
		req.Header.Set("Authorization", f.Token)
	} else {
		req.Header.Set("Authorization", "Bearer "+f.Token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, false, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, false, err
	}
	var rep promReply
	if err := json.Unmarshal(data, &rep); err != nil || resp.StatusCode != 200 || rep.Status != "success" {
		msg := rep.Error
		if msg == "" {
			msg = strings.TrimSpace(string(data))
		}
		return 0, false, fmt.Errorf("%s: %s", resp.Status, msg)
	}
	if len(rep.Data.Result) == 0 {
		return 0, false, nil
	}
	var text string
	if err := json.Unmarshal(rep.Data.Result[0].Value[1], &text); err != nil {
		return 0, false, err
	}
	x, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsNaN(x) {
		return 0, false, err
	}
	return x, true, nil
}
