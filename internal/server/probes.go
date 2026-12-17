package server

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
	"github.com/Kori1c/ecs-controller/internal/cloud"
	"github.com/Kori1c/ecs-controller/internal/worker"
)

var safeShellEmbedRe = regexp.MustCompile(`^[A-Za-z0-9._~:/?#\[\]@!$&()*+,;=%-]*$`)

func safeShellString(s string) string {
	s = strings.TrimSpace(s)
	if !safeShellEmbedRe.MatchString(s) || strings.Contains(s, "'") || strings.Contains(s, "\n") || strings.Contains(s, "\r") {
		return ""
	}
	return s
}

func (s *Server) handleProbeInstallScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")

	defaultEndpoint := ""
	defaultToken := ""
	if tok := bearerOrHeaderToken(r); tok != "" {
		if probe, err := s.Store.GetProbeByToken(tok); err == nil && probe != nil {
			base := safeShellString(s.publicBaseURL(r))
			cleanTok := safeShellString(tok)
			if base != "" && cleanTok != "" {
				defaultEndpoint = base + "/api/probe/report"
				defaultToken = cleanTok
			}
		}
	}

	script := strings.NewReplacer(
		"__DEFAULT_ENDPOINT__", defaultEndpoint,
		"__DEFAULT_TOKEN__", defaultToken,
	).Replace(probeInstallScriptTemplate)

	_, _ = w.Write([]byte(script))
}

const probeInstallScriptTemplate = `#!/bin/sh
set -eu

ENDPOINT='__DEFAULT_ENDPOINT__'
TOKEN='__DEFAULT_TOKEN__'
IFACE=""
OFFSET_GB=""
UNINSTALL=0
KEEP_VNSTAT=0

while [ $# -gt 0 ]; do
  case "$1" in
    --endpoint) ENDPOINT="$2"; shift 2 ;;
    --token) TOKEN="$2"; shift 2 ;;
    --iface) IFACE="$2"; shift 2 ;;
    --offset) OFFSET_GB="$2"; shift 2 ;;
    --uninstall) UNINSTALL=1; shift ;;
    --keep-vnstat) KEEP_VNSTAT=1; shift ;;
    *) echo "Unknown argument: $1" >&2; exit 2 ;;
  esac
done

AGENT_BIN="/usr/local/bin/ecs-traffic-probe"
STATE_DIR="/var/lib/ecs-traffic-probe"
ENV_FILE="/etc/ecs-traffic-probe.env"
VNSTAT_BAK="/etc/vnstat.conf.ecsbkp"

if [ "$UNINSTALL" -eq 1 ]; then
  if [ -f "$ENV_FILE" ]; then
    # shellcheck disable=SC1090
    . "$ENV_FILE" || true
  fi
  UNINSTALL_URL=""
  if [ -n "${PROBE_ENDPOINT:-}" ]; then
    UNINSTALL_URL=$(printf '%s' "$PROBE_ENDPOINT" | sed 's|/api/probe/report$|/api/probe/uninstall|')
  elif [ -n "$ENDPOINT" ]; then
    UNINSTALL_URL=$(printf '%s' "$ENDPOINT" | sed 's|/api/probe/report$|/api/probe/uninstall|')
  fi
  USE_TOK="${PROBE_TOKEN:-$TOKEN}"
  if [ -n "$UNINSTALL_URL" ] && [ -n "$USE_TOK" ] && command -v curl >/dev/null 2>&1; then
    curl -fsS -m 6 -X POST "$UNINSTALL_URL" -H "Authorization: Bearer ${USE_TOK}" >/dev/null 2>&1 || true
  fi

  if command -v systemctl >/dev/null 2>&1; then
    systemctl disable --now ecs-traffic-probe.timer 2>/dev/null || true
    rm -f /etc/systemd/system/ecs-traffic-probe.service /etc/systemd/system/ecs-traffic-probe.timer
    rm -rf /etc/systemd/system/vnstat.service.d/ecs-tz.conf 2>/dev/null || true
    systemctl daemon-reload 2>/dev/null || true
  fi
  if [ -f /etc/local.d/ecs-traffic-probe.start ]; then
    rm -f /etc/local.d/ecs-traffic-probe.start
  fi
  if command -v crontab >/dev/null 2>&1; then
    (crontab -l 2>/dev/null | grep -v "ecs-traffic-probe" || true) | crontab - 2>/dev/null || true
  fi
  if [ "$KEEP_VNSTAT" -eq 0 ] && [ -f "$VNSTAT_BAK" ]; then
    mv -f "$VNSTAT_BAK" /etc/vnstat.conf || true
    if command -v systemctl >/dev/null 2>&1; then
      systemctl restart vnstat 2>/dev/null || true
    elif command -v rc-service >/dev/null 2>&1; then
      rc-service vnstatd restart 2>/dev/null || true
    fi
  fi
  rm -rf "$AGENT_BIN" "$STATE_DIR" "$ENV_FILE"
  echo "ECS traffic probe uninstalled cleanly."
  exit 0
fi

if [ -z "$ENDPOINT" ] || [ -z "$TOKEN" ]; then
  echo "Usage: install.sh --endpoint <https://panel/api/probe/report> --token <ecsp_...> [--iface eth0] [--offset 0]" >&2
  exit 2
fi

BASE_URL=$(printf '%s' "$ENDPOINT" | sed 's|/api/probe/report$||')

# Ensure curl, tzdata, and vnstat are installed across Debian/Ubuntu, Alpine, RHEL/Alma/Rocky.
install_deps() {
  NEED_CURL=0; NEED_VNSTAT=0; NEED_TZ=0
  command -v curl >/dev/null 2>&1 || NEED_CURL=1
  command -v vnstat >/dev/null 2>&1 || NEED_VNSTAT=1
  [ -f /usr/share/zoneinfo/Asia/Shanghai ] || NEED_TZ=1
  if [ "$NEED_CURL" -eq 0 ] && [ "$NEED_VNSTAT" -eq 0 ] && [ "$NEED_TZ" -eq 0 ]; then
    return 0
  fi
  if command -v apt-get >/dev/null 2>&1; then
    export DEBIAN_FRONTEND=noninteractive
    apt-get update -qq >/dev/null 2>&1 || true
    apt-get install -y -qq curl vnstat tzdata >/dev/null 2>&1 || true
  elif command -v apk >/dev/null 2>&1; then
    apk add --no-cache curl vnstat tzdata >/dev/null 2>&1 || {
      sed -i 's/dl-cdn.alpinelinux.org/mirrors.aliyun.com/g' /etc/apk/repositories 2>/dev/null || true
      apk update >/dev/null 2>&1 || true
      apk add --no-cache curl vnstat tzdata >/dev/null 2>&1 || true
    }
    apk add --no-cache vnstat-openrc >/dev/null 2>&1 || true
  elif command -v dnf >/dev/null 2>&1; then
    dnf install -y -q epel-release >/dev/null 2>&1 || true
    dnf install -y -q curl vnstat tzdata >/dev/null 2>&1 || true
  elif command -v yum >/dev/null 2>&1; then
    yum install -y -q epel-release >/dev/null 2>&1 || true
    yum install -y -q curl vnstat tzdata >/dev/null 2>&1 || true
  fi
}
install_deps

if [ -z "$IFACE" ]; then
  IFACE=$(ip route show default 2>/dev/null | awk '/default/ {for(i=1;i<=NF;i++) if($i=="dev"){print $(i+1); exit}}' || true)
fi
if [ -z "$IFACE" ]; then
  IFACE=$(awk -F: 'NR>2 {gsub(/ /,"",$1); if($1!="lo" && $1!~"^(docker|br-|veth|virbr|tun|tap|wg|tailscale)"){print $1; exit}}' /proc/net/dev)
fi

# Configure vnstat for 1-minute SaveInterval and Beijing natural-month alignment (UseUTC 0 + TZ=Asia/Shanghai).
if command -v vnstat >/dev/null 2>&1 && [ -f /etc/vnstat.conf ]; then
  if [ ! -f "$VNSTAT_BAK" ]; then
    cp -f /etc/vnstat.conf "$VNSTAT_BAK" 2>/dev/null || true
  fi
  if grep -q '^[#; ]*SaveInterval' /etc/vnstat.conf; then
    sed -i 's/^[#; ]*SaveInterval.*/SaveInterval 1/' /etc/vnstat.conf
  else
    echo "SaveInterval 1" >> /etc/vnstat.conf
  fi
  if grep -q '^[#; ]*UseUTC' /etc/vnstat.conf; then
    sed -i 's/^[#; ]*UseUTC.*/UseUTC 0/' /etc/vnstat.conf
  else
    echo "UseUTC 0" >> /etc/vnstat.conf
  fi
  if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
    mkdir -p /etc/systemd/system/vnstat.service.d
    cat > /etc/systemd/system/vnstat.service.d/ecs-tz.conf <<'TZEOF'
[Service]
Environment="TZ=Asia/Shanghai"
TZEOF
    systemctl daemon-reload 2>/dev/null || true
    systemctl enable --now vnstat 2>/dev/null || true
    systemctl restart vnstat 2>/dev/null || true
  elif command -v rc-service >/dev/null 2>&1; then
    if [ -d /etc/conf.d ]; then
      grep -q 'Asia/Shanghai' /etc/conf.d/vnstatd 2>/dev/null || echo 'export TZ="Asia/Shanghai"' >> /etc/conf.d/vnstatd
    fi
    rc-update add vnstatd default >/dev/null 2>&1 || true
    TZ=Asia/Shanghai rc-service vnstatd restart >/dev/null 2>&1 || TZ=Asia/Shanghai vnstatd -d >/dev/null 2>&1 || true
  else
    TZ=Asia/Shanghai vnstatd -d >/dev/null 2>&1 || true
  fi
  if [ -n "$IFACE" ]; then
    vnstat --add -i "$IFACE" >/dev/null 2>&1 || vnstat -u -i "$IFACE" >/dev/null 2>&1 || true
  fi
fi

# Interactive cloud-reading offset calibration when running interactively and --offset is omitted.
if [ -z "$OFFSET_GB" ] && command -v curl >/dev/null 2>&1; then
  CFG_JSON=$(curl -fsS -m 6 "${BASE_URL}/api/probe/config" -H "Authorization: Bearer ${TOKEN}" 2>/dev/null || true)
  API_GB=$(printf '%s' "$CFG_JSON" | sed -n 's/.*"api_gb":\([0-9.][0-9.]*\).*/\1/p')
  if [ -z "$API_GB" ]; then API_GB="0"; fi
  if [ -t 0 ] && [ -r /dev/tty ]; then
    printf "当前面板云端已记录流量约 %s GB，输入本月初始校准偏移 GB [回车默认 %s]: " "$API_GB" "$API_GB" > /dev/tty
    read -r USER_OFFSET < /dev/tty || USER_OFFSET=""
    OFFSET_GB="${USER_OFFSET:-$API_GB}"
  fi
fi

CLEAN_ENDPOINT=$(printf '%s' "$ENDPOINT" | tr -d "'\r\n ")
CLEAN_TOKEN=$(printf '%s' "$TOKEN" | tr -dc 'A-Za-z0-9._~-')
CLEAN_IFACE=$(printf '%s' "$IFACE" | tr -dc 'A-Za-z0-9._:-')
CLEAN_OFFSET=$(printf '%s' "$OFFSET_GB" | awk '/^[0-9]+(\.[0-9]+)?$/ {print $0}')

mkdir -p "$STATE_DIR"
chmod 700 "$STATE_DIR"
{
  printf "PROBE_ENDPOINT='%s'\n" "$CLEAN_ENDPOINT"
  printf "PROBE_TOKEN='%s'\n" "$CLEAN_TOKEN"
  printf "PROBE_IFACE='%s'\n" "$CLEAN_IFACE"
  printf "PROBE_INIT_OFFSET_GB='%s'\n" "$CLEAN_OFFSET"
} > "$ENV_FILE"
chmod 600 "$ENV_FILE"

cat > "$AGENT_BIN" <<'AGENT'
#!/bin/sh
set -eu
# shellcheck disable=SC1091
. /etc/ecs-traffic-probe.env

STATE_FILE="/var/lib/ecs-traffic-probe/state"
MONTH=$(TZ=Asia/Shanghai date +%Y-%m)
NOW=$(date +%s)
IFACE="${PROBE_IFACE:-}"
if [ -z "$IFACE" ]; then
  IFACE=$(ip route show default 2>/dev/null | awk '/default/ {for(i=1;i<=NF;i++) if($i=="dev"){print $(i+1); exit}}' || true)
fi
if [ -z "$IFACE" ]; then
  IFACE=$(awk -F: 'NR>2 {gsub(/ /,"",$1); if($1!="lo" && $1!~"^(docker|br-|veth|virbr|tun|tap|wg|tailscale)"){print $1; exit}}' /proc/net/dev)
fi

NET_PAIR=$(sed 's/:/: /' /proc/net/dev | awk -v dev="${IFACE}:" '$1 == dev {print $2, $10; exit}')
if [ -z "$NET_PAIR" ]; then
  exit 0
fi
CUR_RX=$(printf '%s' "$NET_PAIR" | awk '{print $1}')
CUR_TX=$(printf '%s' "$NET_PAIR" | awk '{print $2}')

PREV_MONTH=""
PREV_TS=0
PREV_RX=0
PREV_TX=0
ACC_RX=0
ACC_TX=0
PEAK_RX=0
PEAK_TX=0
OFFSET_SENT=0
if [ -f "$STATE_FILE" ]; then
  # shellcheck disable=SC1090
  . "$STATE_FILE" || true
fi

RATE_BPS=0
if [ "$PREV_MONTH" != "$MONTH" ]; then
  ACC_RX=0
  ACC_TX=0
  PEAK_RX=0
  PEAK_TX=0
  PREV_RX="$CUR_RX"
  PREV_TX="$CUR_TX"
  PREV_TS="$NOW"
else
  DRX=$(awk -v c="$CUR_RX" -v p="$PREV_RX" 'BEGIN{printf "%.0f", (c>=p ? c-p : c)}')
  DTX=$(awk -v c="$CUR_TX" -v p="$PREV_TX" 'BEGIN{printf "%.0f", (c>=p ? c-p : c)}')
  ACC_RX=$(awk -v a="$ACC_RX" -v d="$DRX" 'BEGIN{printf "%.0f", a+d}')
  ACC_TX=$(awk -v a="$ACC_TX" -v d="$DTX" 'BEGIN{printf "%.0f", a+d}')
  DT=$(( NOW - PREV_TS ))
  if [ "$DT" -gt 0 ]; then
    RATE_BPS=$(awk -v d="$DTX" -v t="$DT" 'BEGIN{printf "%.0f", (d*8)/t}')
  fi
fi

TX_MONTHLY="$ACC_TX"
RX_MONTHLY="$ACC_RX"
SOURCE="procfs"

if command -v vnstat >/dev/null 2>&1; then
  ONELINE=$(TZ=Asia/Shanghai vnstat --oneline b -i "$IFACE" 2>/dev/null || true)
  if [ -n "$ONELINE" ]; then
    VN_PAIR=$(printf '%s' "$ONELINE" | awk -F';' -v m="$MONTH" '
      NF >= 10 && index($8, m) == 1 && $9 ~ /^[0-9]+$/ && $10 ~ /^[0-9]+$/ { print $9, $10 }
    ')
    if [ -n "$VN_PAIR" ]; then
      V_RX=$(printf '%s' "$VN_PAIR" | awk '{print $1}')
      V_TX=$(printf '%s' "$VN_PAIR" | awk '{print $2}')
      if awk -v v="$V_TX" -v t="$TX_MONTHLY" 'BEGIN{exit !(v>t)}'; then TX_MONTHLY="$V_TX"; SOURCE="vnstat"; fi
      if awk -v v="$V_RX" -v r="$RX_MONTHLY" 'BEGIN{exit !(v>r)}'; then RX_MONTHLY="$V_RX"; SOURCE="vnstat"; fi
    fi
  fi
fi

if awk -v cur="$RX_MONTHLY" -v pk="$PEAK_RX" 'BEGIN{exit !(cur>pk)}'; then PEAK_RX="$RX_MONTHLY"; else RX_MONTHLY="$PEAK_RX"; fi
if awk -v cur="$TX_MONTHLY" -v pk="$PEAK_TX" 'BEGIN{exit !(cur>pk)}'; then PEAK_TX="$TX_MONTHLY"; else TX_MONTHLY="$PEAK_TX"; fi

OFFSET_FIELD=""
if [ "$OFFSET_SENT" -eq 0 ] && [ -n "${PROBE_INIT_OFFSET_GB:-}" ]; then
  CLEAN_OFF=$(printf '%s' "$PROBE_INIT_OFFSET_GB" | awk '/^[0-9]+(\.[0-9]+)?$/ {print $0}')
  if [ -n "$CLEAN_OFF" ]; then
    OFFSET_FIELD=",\"offset_gb\":${CLEAN_OFF}"
  fi
  OFFSET_SENT=1
fi

cat > "$STATE_FILE" <<EOF
PREV_MONTH="${MONTH}"
PREV_TS=${NOW}
PREV_RX=${CUR_RX}
PREV_TX=${CUR_TX}
ACC_RX=${ACC_RX}
ACC_TX=${ACC_TX}
PEAK_RX=${PEAK_RX}
PEAK_TX=${PEAK_TX}
OFFSET_SENT=${OFFSET_SENT}
EOF

HOST=$(hostname 2>/dev/null | tr -dc 'A-Za-z0-9._-' || echo unknown)
SAFE_IFACE=$(printf '%s' "$IFACE" | tr -dc 'A-Za-z0-9._:-')
PAYLOAD=$(printf '{"month":"%s","iface":"%s","hostname":"%s","source":"%s","tx_bytes":%s,"rx_bytes":%s,"rate_bps":%s%s}' \
  "$MONTH" "$SAFE_IFACE" "$HOST" "$SOURCE" "$TX_MONTHLY" "$RX_MONTHLY" "$RATE_BPS" "$OFFSET_FIELD")

curl -fsS -m 10 -X POST "$PROBE_ENDPOINT" \
  -H "Authorization: Bearer ${PROBE_TOKEN}" \
  -H "Content-Type: application/json" \
  -d "$PAYLOAD" >/dev/null
AGENT
chmod 755 "$AGENT_BIN"

if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
  cat > /etc/systemd/system/ecs-traffic-probe.service <<EOF
[Unit]
Description=ECS Controller Local Traffic Probe
After=network-online.target

[Service]
Type=oneshot
Environment="TZ=Asia/Shanghai"
ExecStart=${AGENT_BIN}
EOF
  cat > /etc/systemd/system/ecs-traffic-probe.timer <<EOF
[Unit]
Description=Run ECS Traffic Probe every 60 seconds

[Timer]
OnBootSec=15s
OnUnitActiveSec=60s
AccuracySec=5s

[Install]
WantedBy=timers.target
EOF
  systemctl daemon-reload
  systemctl enable --now ecs-traffic-probe.timer
  "$AGENT_BIN" || true
  echo "ECS traffic probe installed and active via systemd timer (every 60s, POSIX + vnstat 1m)."
else
  if command -v rc-update >/dev/null 2>&1; then
    rc-update add crond default >/dev/null 2>&1 || rc-update add cron default >/dev/null 2>&1 || true
    rc-service crond start >/dev/null 2>&1 || rc-service cron start >/dev/null 2>&1 || true
  fi
  (crontab -l 2>/dev/null | grep -v "ecs-traffic-probe" || true; echo "* * * * * ${AGENT_BIN} >/dev/null 2>&1") | crontab -
  "$AGENT_BIN" || true
  echo "ECS traffic probe installed and active via crontab (every 60s, POSIX + vnstat 1m)."
fi
`

func (s *Server) handleProbeConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		s.error(w, http.StatusMethodNotAllowed, "仅支持 GET 请求")
		return
	}
	token := bearerOrHeaderToken(r)
	probe, err := s.Store.GetProbeByToken(token)
	if err != nil || probe == nil {
		s.error(w, http.StatusUnauthorized, "探针 Token 无效")
		return
	}
	acc, err := s.Store.Account(probe.AccountID, false)
	if err != nil || acc == nil {
		s.error(w, http.StatusNotFound, "实例不存在")
		return
	}
	quota := s.Store.PoolLimit(*acc)
	s.json(w, http.StatusOK, map[string]any{
		"ok":          true,
		"account_id":  acc.ID,
		"instance_id": acc.InstanceID,
		"region_id":   acc.RegionID,
		"net_mode":    probe.NetMode,
		"quota_gb":    quota,
		"api_gb":      acc.TrafficUsed,
		"month":       app.BillingNow(time.Now()).Format("2006-01"),
	})
}

func (s *Server) handleProbeUninstall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.error(w, http.StatusMethodNotAllowed, "仅支持 POST 请求")
		return
	}
	token := bearerOrHeaderToken(r)
	probe, err := s.Store.GetProbeByToken(token)
	if err != nil || probe == nil {
		s.error(w, http.StatusUnauthorized, "探针 Token 无效")
		return
	}
	_ = s.Store.DeleteProbe(probe.AccountID)
	s.Store.AddLog("info", fmt.Sprintf("探针已从实例 %s 卸载并自动注销", probe.InstanceID))
	s.json(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleProbeReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.error(w, http.StatusMethodNotAllowed, "仅支持 POST 请求")
		return
	}
	token := bearerOrHeaderToken(r)
	probe, err := s.Store.GetProbeByToken(token)
	if err != nil || probe == nil {
		s.error(w, http.StatusUnauthorized, "探针 Token 无效")
		return
	}
	data, err := readJSON(r)
	if err != nil {
		s.error(w, http.StatusBadRequest, err.Error())
		return
	}
	now := time.Now()
	month := stringValue(data["month"])
	if month == "" {
		month = app.BillingNow(now).Format("2006-01")
	}
	if month != app.BillingNow(now).Format("2006-01") || data["tx_bytes"] == nil {
		s.error(w, 400, "需要本月的出站字节数")
		return
	}
	tx, valid := data["tx_bytes"].(float64)
	if !valid || tx < 0 || tx > 1<<51 {
		s.error(w, 400, "出站计数异常")
		return
	}
	rx := numberFloat(data["rx_bytes"])
	if rx < 0 || rx > 1<<51 {
		s.error(w, 400, "入站计数异常")
		return
	}
	if probe.LastReportAt > 0 && probe.BillingMonth == month && tx > probe.TxBytes {
		a, e := s.Store.Account(probe.AccountID, false)
		if e == nil && a.InternetBandwidth > 0 {
			seconds := max(now.Unix()-probe.LastReportAt, 1)
			if tx-probe.TxBytes > float64(seconds+10)*float64(a.InternetBandwidth)*1e6/8*2+(1<<30) {
				s.error(w, 422, "出站增量异常，等待复核")
				return
			}
		}
	}

	account, accErr := s.Store.Account(probe.AccountID, false)
	quotaLimit := 0.0
	if accErr == nil && account != nil {
		quotaLimit = s.Store.PoolLimit(*account)
	}

	candidateBytes := tx
	if probe.NetMode == "shared_bw" && rx > candidateBytes {
		candidateBytes = rx
	}
	candidateOffsetBytes := probe.CalibrationOffsetBytes
	if probe.BillingMonth != month {
		candidateOffsetBytes = 0
	}
	hasValidOffset := false
	var requestedOffsetBytes float64
	if rawOff, hasOff := data["offset_gb"]; hasOff {
		offGB := numberFloat(rawOff)
		if offGB >= 0 && (quotaLimit <= 0 || offGB <= quotaLimit) {
			hasValidOffset = true
			requestedOffsetBytes = offGB * (1 << 30)
			candidateOffsetBytes = requestedOffsetBytes
		}
	}

	if accErr == nil && account != nil {
		candidateGB := (candidateBytes + candidateOffsetBytes) / (1 << 30)
		apiAvail := account.TrafficAPIStatus == "ok" && account.TrafficBillingMonth == month
		if !worker.ProbeGuardValid(candidateGB, account.TrafficUsed, quotaLimit, apiAvail) {
			s.json(w, http.StatusOK, map[string]any{
				"ok":              false,
				"effective_gb":    probe.EffectiveGB,
				"net_mode":        probe.NetMode,
				"max_traffic":     quotaLimit,
				"over_threshold":  false,
				"outlier_ignored": true,
				"reason":          "探针读数超出合理范围，已忽略",
			})
			return
		}
	}

	if hasValidOffset {
		_, _ = s.Store.SetProbeCalibrationOffset(probe.AccountID, requestedOffsetBytes)
	}

	updated, err := s.Store.RecordProbeReport(
		probe.AccountID,
		month,
		stringValue(data["iface"]),
		stringValue(data["hostname"]),
		fallback(stringValue(data["source"]), "procfs"),
		tx,
		rx,
		numberFloat(data["rate_bps"]),
		now,
	)
	if err != nil {
		s.error(w, http.StatusInternalServerError, "探针上报保存失败: "+err.Error())
		return
	}

	overThreshold := false
	if accErr == nil && account != nil {
		used, peers, poolErr := s.Store.ProbePool(*account)
		if poolErr != nil {
			s.error(w, 500, "流量池读取失败")
			return
		}
		threshold := numberFloat(s.Store.GetSetting("traffic_threshold", "95"))
		if threshold <= 0 || threshold > 100 {
			threshold = 95
		}
		if quotaLimit > 0 && used >= quotaLimit*threshold/100 {
			overThreshold = true
			go func() {
				for _, member := range peers {
					if member.InstanceStatus == "Running" {
						s.enforceProbeProtection(member.ID, used)
					}
				}
			}()
		}
	}

	s.json(w, http.StatusOK, map[string]any{
		"ok":              true,
		"effective_gb":    updated.EffectiveGB,
		"net_mode":        updated.NetMode,
		"max_traffic":     quotaLimit,
		"over_threshold":  overThreshold,
		"outlier_ignored": false,
	})
}

func (s *Server) enforceProbeProtection(accountID int64, probeGB float64) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	account, err := s.Store.Account(accountID, false)
	if err != nil || account == nil || account.InstanceStatus != "Running" || account.CloudPresence == "missing" {
		return
	}
	w := s.helperWorker()
	threshold, _ := strconv.ParseFloat(s.Store.GetSetting("traffic_threshold", "95"), 64)
	if threshold <= 0 || threshold > 100 {
		threshold = 95
	}
	thresholdAction := s.Store.GetSetting("threshold_action", "stop_and_notify")
	shutdownMode := s.Store.GetSetting("shutdown_mode", "KeepCharging")
	client := s.clientForAccount(*account)
	if client == nil {
		return
	}
	_ = w.ApplyImmediateProtection(ctx, client, account, probeGB, threshold, thresholdAction, shutdownMode)
}

func probeCommands(baseURL, token string) (installCmd, headerInstallCmd, uninstallCmd string) {
	uninstallCmd = fmt.Sprintf("curl -fsSL %s/probe/install.sh | sh -s -- --uninstall", baseURL)
	if token != "" {
		installCmd = fmt.Sprintf("curl -fsSL %s/probe/install.sh | sh -s -- --endpoint %s/api/probe/report --token %s", baseURL, baseURL, token)
		headerInstallCmd = fmt.Sprintf("curl -fsSL -H 'Authorization: Bearer %s' %s/probe/install.sh | sh", token, baseURL)
	}
	return
}

func (s *Server) getProbeAction(w http.ResponseWriter, r *http.Request, data map[string]any) {
	id := int64(number(data["accountId"], number(r.URL.Query().Get("accountId"), 0)))
	if id <= 0 {
		probes, err := s.Store.ListProbes()
		if err != nil {
			s.error(w, http.StatusInternalServerError, "读取探针列表失败")
			return
		}
		s.json(w, http.StatusOK, map[string]any{"success": true, "data": probes})
		return
	}
	acc, err := s.Store.Account(id, false)
	if err != nil {
		s.error(w, http.StatusNotFound, "实例不存在")
		return
	}
	probe, err := s.Store.GetProbeByAccount(id)
	if err != nil {
		s.error(w, http.StatusInternalServerError, "读取探针失败")
		return
	}
	baseURL := s.publicBaseURL(r)
	tok := ""
	if probe != nil {
		tok = probe.Token
	}
	installCmd, headerCmd, uninstallCmd := probeCommands(baseURL, tok)
	s.json(w, http.StatusOK, map[string]any{
		"success":          true,
		"data":             probe,
		"instanceId":       acc.InstanceID,
		"apiGb":            acc.TrafficUsed,
		"quotaGb":          s.Store.PoolLimit(*acc),
		"installCmd":       installCmd,
		"headerInstallCmd": headerCmd,
		"uninstallCmd":     uninstallCmd,
	})
}

func (s *Server) createProbeTokenAction(w http.ResponseWriter, r *http.Request, data map[string]any) {
	id := int64(number(data["accountId"], 0))
	acc, err := s.Store.Account(id, false)
	if err != nil {
		s.error(w, http.StatusNotFound, "实例不存在")
		return
	}
	probe, err := s.Store.EnsureProbeWithMode(id, acc.InstanceID, truthy(data["rotate"]), stringValue(data["netMode"]))
	if err != nil {
		s.error(w, http.StatusInternalServerError, "生成探针密钥失败: "+err.Error())
		return
	}
	baseURL := s.publicBaseURL(r)
	installCmd, headerCmd, uninstallCmd := probeCommands(baseURL, probe.Token)
	s.json(w, http.StatusOK, map[string]any{
		"success":          true,
		"data":             probe,
		"installCmd":       installCmd,
		"headerInstallCmd": headerCmd,
		"uninstallCmd":     uninstallCmd,
	})
}

func (s *Server) setProbeModeAction(w http.ResponseWriter, data map[string]any) {
	id := int64(number(data["accountId"], 0))
	if id <= 0 {
		s.error(w, http.StatusBadRequest, "实例 ID 无效")
		return
	}
	acc, err := s.Store.Account(id, false)
	if err != nil || acc == nil {
		s.error(w, http.StatusNotFound, "实例不存在")
		return
	}
	var updated *app.TrafficProbe
	if mode := stringValue(data["netMode"]); mode != "" {
		if existing, _ := s.Store.GetProbeByAccount(id); existing == nil {
			updated, err = s.Store.EnsureProbeWithMode(id, acc.InstanceID, false, mode)
		} else {
			updated, err = s.Store.SetProbeNetMode(id, mode)
		}
		if err != nil {
			s.error(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if rawOff, hasOff := data["calibrationOffsetGb"]; hasOff {
		offGB := numberFloat(rawOff)
		limit := s.Store.PoolLimit(*acc)
		if offGB < 0 || (limit > 0 && offGB > limit*1.5) {
			s.error(w, http.StatusBadRequest, "校准偏移值超出流量池合理范围")
			return
		}
		updated, err = s.Store.SetProbeCalibrationOffset(id, offGB*(1<<30))
		if err != nil {
			s.error(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if updated == nil {
		updated, _ = s.Store.GetProbeByAccount(id)
	}
	s.json(w, http.StatusOK, map[string]any{"success": true, "data": updated})
}

func (s *Server) deleteProbeAction(w http.ResponseWriter, data map[string]any) {
	id := int64(number(data["accountId"], 0))
	if err := s.Store.DeleteProbe(id); err != nil {
		s.error(w, http.StatusInternalServerError, "删除探针失败")
		return
	}
	s.json(w, http.StatusOK, map[string]any{"success": true})
}

func (s *Server) helperWorker() *worker.Worker {
	return &worker.Worker{
		AsyncNotifications: true, Store: s.Store,
		Cloud: s.Cloud,
		CloudFactory: func(group app.AccountGroup) cloud.Client {
			if s.CloudFactory != nil {
				return s.CloudFactory(app.Account{AccessKeyID: group.AccessKeyID, AccessKeySecret: group.AccessKeySecret, RegionID: group.RegionID, SiteType: group.SiteType})
			}
			return s.Cloud
		},
		Log: s.Log,
	}
}

func (s *Server) publicBaseURL(r *http.Request) string {
	if configured := strings.TrimSpace(s.Store.GetSetting("public_url", "")); configured != "" {
		if u, err := url.Parse(configured); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
			return strings.TrimRight(configured, "/")
		}
	}
	host := s.forwardedHost(r)
	if host == "" {
		host = r.Host
	}
	return s.requestOrigin(r, host)
}

func bearerOrHeaderToken(r *http.Request) string {
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); auth != "" {
		if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			return strings.TrimSpace(auth[7:])
		}
	}
	if key := strings.TrimSpace(r.Header.Get("X-API-Key")); key != "" {
		return key
	}
	return strings.TrimSpace(r.URL.Query().Get("api_key"))
}
