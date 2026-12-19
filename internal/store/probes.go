package store

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
)

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomSecret(prefix string, n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b), nil
}

func normalizeProbeNetMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "shared_bw", "cbwp", "shared":
		return "shared_bw"
	default:
		return "eip"
	}
}

func (s *Store) EnsureProbe(accountID int64, instanceID string, rotate bool) (*app.TrafficProbe, error) {
	return s.EnsureProbeWithMode(accountID, instanceID, rotate, "")
}

func (s *Store) EnsureProbeWithMode(accountID int64, instanceID string, rotate bool, netMode string) (*app.TrafficProbe, error) {
	existing, _ := s.GetProbeByAccount(accountID)
	if !rotate && existing != nil {
		if netMode != "" && normalizeProbeNetMode(netMode) != existing.NetMode {
			return s.SetProbeNetMode(accountID, netMode)
		}
		return existing, nil
	}
	mode := "eip"
	if netMode != "" {
		mode = normalizeProbeNetMode(netMode)
	} else if existing != nil && existing.NetMode != "" {
		mode = existing.NetMode
	}
	token, err := randomSecret("ecsp_", 24)
	if err != nil {
		return nil, err
	}
	sealed, err := s.Seal(token)
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	month := app.BillingNow(time.Now()).Format("2006-01")
	_, err = s.DB.Exec(`INSERT INTO traffic_probes(account_id,instance_id,token_hash,token_encrypted,enabled,net_mode,billing_month,created_at,updated_at)
		VALUES(?,?,?,?,1,?,?,?,?)
		ON CONFLICT(account_id) DO UPDATE SET instance_id=excluded.instance_id,token_hash=excluded.token_hash,token_encrypted=excluded.token_encrypted,enabled=1,net_mode=excluded.net_mode,updated_at=excluded.updated_at`,
		accountID, instanceID, hashToken(token), sealed, mode, month, now, now)
	if err != nil {
		return nil, err
	}
	return s.GetProbeByAccount(accountID)
}

func (s *Store) SetProbeNetMode(accountID int64, netMode string) (*app.TrafficProbe, error) {
	existing, err := s.GetProbeByAccount(accountID)
	if err != nil || existing == nil {
		return nil, fmt.Errorf("探针不存在")
	}
	mode := normalizeProbeNetMode(netMode)
	monthly := existing.TxBytes
	if mode == "shared_bw" && existing.RxBytes > monthly {
		monthly = existing.RxBytes
	}
	peak := existing.PeakBytes
	if mode == "eip" && existing.NetMode == "shared_bw" {
		// Switching from max(rx,tx) to outbound-only: drop inbound peak contribution.
		peak = monthly + existing.CalibrationOffsetBytes
	} else if monthly+existing.CalibrationOffsetBytes > peak {
		peak = monthly + existing.CalibrationOffsetBytes
	}
	_, err = s.DB.Exec(`UPDATE traffic_probes SET net_mode=?,monthly_bytes=?,peak_bytes=?,updated_at=? WHERE account_id=?`,
		mode, monthly, peak, time.Now().Unix(), accountID)
	if err != nil {
		return nil, err
	}
	return s.GetProbeByAccount(accountID)
}

func (s *Store) SetProbeCalibrationOffset(accountID int64, offsetBytes float64) (*app.TrafficProbe, error) {
	if offsetBytes < 0 {
		offsetBytes = 0
	}
	existing, err := s.GetProbeByAccount(accountID)
	if err != nil || existing == nil {
		return nil, fmt.Errorf("探针不存在")
	}
	month := app.BillingNow(time.Now()).Format("2006-01")
	monthly := existing.MonthlyBytes
	if existing.BillingMonth != month {
		monthly = 0
	}
	peak := monthly + offsetBytes
	_, err = s.DB.Exec(`UPDATE traffic_probes SET billing_month=?,monthly_bytes=?,calibration_offset_bytes=?,peak_bytes=?,updated_at=? WHERE account_id=?`,
		month, monthly, offsetBytes, peak, time.Now().Unix(), accountID)
	if err != nil {
		return nil, err
	}
	return s.GetProbeByAccount(accountID)
}

const probeSelectCols = `id,account_id,instance_id,token_hash,token_encrypted,enabled,COALESCE(net_mode,'eip'),iface,billing_month,tx_bytes,rx_bytes,monthly_bytes,COALESCE(peak_bytes,0),calibration_offset_bytes,last_rate_bps,hostname,source,last_report_at,created_at,updated_at`

func (s *Store) GetProbeByAccount(accountID int64) (*app.TrafficProbe, error) {
	row := s.DB.QueryRow(`SELECT `+probeSelectCols+` FROM traffic_probes WHERE account_id=? LIMIT 1`, accountID)
	p, err := s.scanProbe(row, true)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return p, err
}

func (s *Store) GetProbeByToken(token string) (*app.TrafficProbe, error) {
	if token == "" {
		return nil, nil
	}
	row := s.DB.QueryRow(`SELECT `+probeSelectCols+` FROM traffic_probes WHERE token_hash=? AND enabled=1 LIMIT 1`, hashToken(token))
	p, err := s.scanProbe(row, false)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return p, err
}

func (s *Store) ListProbes() ([]app.TrafficProbe, error) {
	rows, err := s.DB.Query(`SELECT ` + probeSelectCols + ` FROM traffic_probes ORDER BY account_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]app.TrafficProbe, 0)
	for rows.Next() {
		p, err := s.scanProbe(rows, false)
		if err != nil {
			return nil, err
		}
		list = append(list, *p)
	}
	return list, rows.Err()
}

func (s *Store) DeleteProbe(accountID int64) error {
	_, err := s.DB.Exec(`DELETE FROM traffic_probes WHERE account_id=?`, accountID)
	return err
}

func (s *Store) RecordProbeReport(accountID int64, month, iface, hostname, source string, txBytes, rxBytes, rateBps float64, now time.Time) (*app.TrafficProbe, error) {
	if month == "" {
		month = app.BillingNow(now).Format("2006-01")
	}
	if txBytes < 0 {
		txBytes = 0
	}
	if rxBytes < 0 {
		rxBytes = 0
	}
	if rateBps < 0 {
		rateBps = 0
	}
	existing, err := s.GetProbeByAccount(accountID)
	if err != nil || existing == nil {
		return nil, fmt.Errorf("探针不存在")
	}
	netMode := normalizeProbeNetMode(existing.NetMode)
	monthlyBytes := txBytes
	if netMode == "shared_bw" && rxBytes > monthlyBytes {
		monthlyBytes = rxBytes
	}
	offset := existing.CalibrationOffsetBytes
	peak := existing.PeakBytes
	if existing.BillingMonth != month {
		offset = 0
		peak = monthlyBytes
	} else if netMode != "shared_bw" && existing.MonthlyBytes > existing.TxBytes {
		// Old builds used max(rx,tx). Never transfer inbound bytes to an offset in eip mode.
		offset = 0
		peak = monthlyBytes
	} else if monthlyBytes < existing.MonthlyBytes {
		// Agent counter reset (e.g. VM reboot or vnstat reset): preserve prior bytes as offset.
		offset += existing.MonthlyBytes - monthlyBytes
	}
	if monthlyBytes+offset > peak {
		peak = monthlyBytes + offset
	}
	_, err = s.DB.Exec(`UPDATE traffic_probes SET iface=?,billing_month=?,tx_bytes=?,rx_bytes=?,monthly_bytes=?,peak_bytes=?,calibration_offset_bytes=?,last_rate_bps=?,hostname=?,source=?,last_report_at=?,updated_at=? WHERE account_id=?`,
		iface, month, txBytes, rxBytes, monthlyBytes, peak, offset, rateBps, hostname, source, now.Unix(), now.Unix(), accountID)
	if err != nil {
		return nil, err
	}
	return s.GetProbeByAccount(accountID)
}

// CalibrateProbe raises calibration_offset_bytes if official cloud CDT/CMS
// reports higher traffic than the probe (e.g., probe was installed mid-month).
func (s *Store) CalibrateProbe(accountID int64, month string, cloudBytes float64) error {
	p, err := s.GetProbeByAccount(accountID)
	if err != nil || p == nil || !p.Enabled || p.BillingMonth != month {
		return err
	}
	currentEffective := max(p.MonthlyBytes+p.CalibrationOffsetBytes, p.PeakBytes)
	if cloudBytes <= currentEffective {
		return nil
	}
	newOffset := cloudBytes - p.MonthlyBytes
	peak := max(p.PeakBytes, cloudBytes)
	_, err = s.DB.Exec(`UPDATE traffic_probes SET calibration_offset_bytes=?,peak_bytes=?,updated_at=? WHERE account_id=?`, newOffset, peak, time.Now().Unix(), accountID)
	return err
}

func (s *Store) scanProbe(scanner interface{ Scan(...any) error }, includeToken bool) (*app.TrafficProbe, error) {
	var p app.TrafficProbe
	var enabled int
	err := scanner.Scan(&p.ID, &p.AccountID, &p.InstanceID, &p.TokenHash, &p.TokenEncrypted, &enabled, &p.NetMode, &p.InterfaceName, &p.BillingMonth, &p.TxBytes, &p.RxBytes, &p.MonthlyBytes, &p.PeakBytes, &p.CalibrationOffsetBytes, &p.LastRateBps, &p.Hostname, &p.Source, &p.LastReportAt, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return nil, err
	}
	p.Enabled = enabled != 0
	p.NetMode = normalizeProbeNetMode(p.NetMode)
	if p.NetMode != "shared_bw" && p.MonthlyBytes > p.TxBytes {
		p.MonthlyBytes = p.TxBytes
		p.CalibrationOffsetBytes = 0
		if p.PeakBytes > p.TxBytes {
			p.PeakBytes = p.TxBytes
		}
	}
	effectiveBytes := p.MonthlyBytes + p.CalibrationOffsetBytes
	if p.PeakBytes > effectiveBytes {
		effectiveBytes = p.PeakBytes
	}
	p.EffectiveGB = effectiveBytes / (1024 * 1024 * 1024)
	// 5-minute online window before falling back to cloud API.
	p.Online = p.LastReportAt > 0 && time.Now().Unix()-p.LastReportAt <= 300
	if includeToken && p.TokenEncrypted != "" {
		if plain, decErr := s.OpenSecret(p.TokenEncrypted); decErr == nil {
			p.Token = plain
		}
	}
	return &p, nil
}
