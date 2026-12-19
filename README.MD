<div align="center">

<img src="image/hero-banner.jpg" alt="ECS Controller Hero Banner" width="100%" />

# ECS Controller — 阿里云 ECS & CDT 智能流量守卫与多机编排控制台

**三口径流量熔断 · 4 步向导无损换 EIP（含共享带宽包） · 时刻表/按月换班 · 单机保活 · 多域名 DNS · 独立 Bark 推送**

[![Docker Image](https://img.shields.io/badge/Docker%20Hub-kori1c%2Fecs--controller-0ea5e9?logo=docker&logoColor=white)](https://hub.docker.com/r/kori1c/ecs-controller)
[![Platform](https://img.shields.io/badge/Arch-linux%2Famd64%20%7C%20linux%2Farm64-10b981?logo=linux&logoColor=white)](https://github.com/Kori1c/ecs-controller/actions)
[![Stack](https://img.shields.io/badge/Stack-Go%201.26%20%2B%20SQLite%20%2B%20Vue%203-f59e0b?logo=go&logoColor=white)](#核心功能全景)
[![License](https://img.shields.io/badge/License-MIT-8b5cf6)](LICENSE)

</div>

> **特性演进与开源致谢**
> - 本项目采用单二进制 Go + SQLite 架构，支持三口径流量校验、费用中心精度对齐、Docker 在线镜像平滑更新与一键晶砂打码设计。
> - 编排与运维套件同时参考融合了 **[`BeacherZ/CDT-Management`](https://github.com/BeacherZ/CDT-Management)（`main` 主分支）** 的核心设计思路（4 步向导无损换 IP 与共享带宽包入组、一日一轮/一月一轮排班与空档停机、单机保活运行窗口、显式多域名 DNS 绑定、纯 POSIX 探针与独立 Bark 推送），特此致谢。

---

## 界面实机预览

> 注：以下所有实机界面截图均基于 **RFC 5737 / RFC 2606 标准演示地址**（`203.0.113.x`、`198.51.100.x`、`example.com`）本地渲染，不含任何真实云资源数据。

<table>
  <tr>
    <td width="50%" align="center">
      <img src="image/01-dashboard-dark.png" alt="暗色流量总览面板" />
      <br /><sub><b>暗色指挥台主题</b> · 多流量池独立护栏、24h/30d 趋势与跨币种账单汇总</sub>
    </td>
    <td width="50%" align="center">
      <img src="image/02-dashboard-masked-light.png" alt="亮色主题与一键晶砂打码" />
      <br /><sub><b>暖昼亮色主题 + 一键打码</b> · 晶砂遮罩自动隐藏全部 IP、密钥、域名与备注</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="image/03-instances-cards.png" alt="实例卡片视图与归属状态" />
      <br /><sub><b>实例卡片视图</b> · 归属标签、关联域名、节省停机告警、旧 IP 一键回退与拖拽排序</sub>
    </td>
    <td width="50%" align="center">
      <img src="image/04-eip-wizard.png" alt="4 步向导式无损更换 EIP" />
      <br /><sub><b>4 步无损换 EIP 向导</b> · 12 项云端属性核对、共享带宽包自动入包与旧 IP 保留回退</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" align="center">
      <img src="image/05-rotation-keepalive.png" alt="联合换班时刻表与流量整点均衡" />
      <br /><sub><b>联合换班 & 整点流量均衡</b> · 24h 时刻表、1–31 日排班、只停不拉与单机保活</sub>
    </td>
    <td width="50%" align="center">
      <img src="image/06-dns-bindings.png" alt="显式多域名 DNS 绑定管理" />
      <br /><sub><b>显式多域名 DNS 绑定</b> · 多域名自由绑定单机或编排组，停机/换 IP 期间绝不写空</sub>
    </td>
  </tr>
</table>

<details>
<summary><b>点击展开查看：四通道事件分发矩阵与独立 Bark 推送配置预览</b></summary>
<br />
<p align="center">
  <img src="image/07-bark-notifications.png" alt="通知分发矩阵与 Bark 独立通道" width="92%" />
</p>
</details>

---

## 核心功能全景

| 模块分类 | 核心能力说明 |
| :--- | :--- |
| **三口径流量监测 & POSIX 探针** | 融合 **CDT 账号官方账单口径** + **CMS 实例混合窗口（3600s + 60s）** + **60 秒级纯 POSIX 本地探针**（`#!/bin/sh` 零 Bash 依赖，兼容 Debian / Ubuntu / Alpine / RHEL；自动配置 `vnstat` 1 分钟落盘与北京时间自然月对齐，支持独立 EIP 出站与共享带宽包 `max(rx, tx)` 口径切换、初始偏移校准、峰值账本防重置与异常尖峰护栏）。 |
| **多级熔断 & 智能节省停机** | 支持 **停机并通知**、**不断电软熔断（解绑 EIP / 独占安全组拦截出站）** 与 **仅告警**；支持全局及实例级独立设置 `StopCharging`（节省停机）或 `KeepCharging`，不支持节省停机时自动回退普通停机并显示「停机仍计费」提醒，网络超时绝不盲目重放。 |
| **4 步向导无损更换 EIP** | 先读取云端 **12 项配置**（`BGP`/`BGP_PRO` 线路、计费方式、独立基准带宽、资源组、删除保护、共享带宽包 `CommonBandwidthPackage`）生成签名核对单；新 EIP 绑定后自动加入原共享带宽包并同步全部关联 DNS；支持 **先保留旧 IP（可一键无损回退或确认后释放）** 与 **换完立即释放**，断点可续。 |
| **联合换班 & 整点流量均衡** | **联合换班（Shift）**：支持一日一轮 `00:00–24:00` 时刻表、一月一轮 `1–31` 日排班（可叠加每日运行窗）与固定小时轮换，支持一键平摊、空档期全组停机待命、连续 3 次且超 180 秒启动卡死自动顺延接替。<br>**流量均衡（Balance）**：支持 `1/3/6/12/24` 小时整点网格评估、「立即均衡」及每成员下班策略（`keep` 只停不拉 / `stop` 自动停机），启停过渡期每 10 秒快轮询收敛。 |
| **单机保活 & 运行窗口** | 按单台实例独立设置每日时间窗口（支持 `24:00` 与跨零点如 `20:00–06:00`）和每月日期窗口（`1–31` 日，小月自动对齐月末）的交集运行；窗口外静默停机不误报异常告警，入编排组自动让位防互搏。 |
| **显式多域名 DNS 绑定** | 支持 **Cloudflare / 阿里云 DNS / 腾讯云 DNSPod / 华为云 DNS**；多条子域名或根域名 `@` 可绑定至任意单机或编排组，支持拖拽排序与手动校验同步；停机、空档或换 IP 过渡期间自动保持原有效解析，绝不写入空记录。 |
| **抢占式（Spot）创建与重建** | 向导创建按量/抢占式实例（`NoSpot` / `SpotAsPriceGo` / `SpotWithPriceLimit`），支持保存为重建模板；监测到阿里云回收时自动按模板重建、复用原 EIP 并迁移域名与保活绑定。 |
| **费用中心（BSS）与预算风控** | 支持中国站（CNY）与国际站（USD）余额查询、月度消费、近 7/14/30 天账单明细、同主账号多密钥自动去重、余额低告警、月度预算上限与按天线性外推保护。 |
| **通知中心、Open API & 备份** | 支持 **SMTP 邮件**、**Telegram 双向控机 Bot**、**独立 Bark 推送通道**（支持自建服务、分组、铃声、HTTP Basic Auth）与 **企业微信 / 钉钉 / 飞书 / Server酱 Webhook**；内置分级 API Key（含 iOS Scriptable 小组件 `/api/v1/widget/summary`）与 Argon2id 跨机自动重加密备份（`.ecsbkp`）。 |
| **双风格界面（经典暖系 & Shadcn UI）** | 保留经典小埋暖昼/夜空主题的同时新增 **Shadcn UI（Neutral / Zinc）** 中性极简设计语言（浅色 / 深色 / 跟随系统），支持顶栏与设置页无刷新一键切换，内置 Lucide 线性图标、双环焦点态、Neutral/Zinc ECharts 趋势图配色与无元数据压缩 WebP 视觉资产（总计 < 7 KB）。 |

---

## 快速部署与升级

### 方式一：一键脚本安装 / 升级（推荐，支持面板在线更新）

```bash
curl -fsSL https://raw.githubusercontent.com/Kori1c/ecs-controller/main/install.sh | bash
```

启动后脚本会输出首次初始化口令（`ECS_SETUP_TOKEN`），也可随时在宿主机读取：

```bash
docker exec ecs-controller printenv ECS_SETUP_TOKEN
```

默认仅监听宿主机回环 `http://127.0.0.1:43211`（推荐配合反向代理 HTTPS 或 SSH 隧道访问；如需公网直连请配置云安全组白名单）。

### 方式二：单容器独立 Docker Compose 部署（无需挂载 `docker.sock`）

若不需要面板内置在线更新服务，也可仅运行无特权主容器：

```bash
mkdir -p ~/ecs-controller && cd ~/ecs-controller
cat > docker-compose.yml <<'EOF'
services:
  ecs-controller:
    image: docker.io/kori1c/ecs-controller:latest
    container_name: ecs-controller
    restart: unless-stopped
    ports:
      - "127.0.0.1:43211:8080"
    volumes:
      - controller_data:/var/lib/ecs-controller
    environment:
      TZ: Asia/Shanghai
      ECS_DATA_DIR: /var/lib/ecs-controller
      ECS_HTTP_ADDR: :8080
      ECS_COOKIE_SECURE: "0"          # 若通过 HTTPS 反向代理访问可改为 "1"
      ECS_MONITOR_INTERVAL: "60"      # 后台巡检周期（秒）
    security_opt:
      - no-new-privileges:true

volumes:
  controller_data:
EOF

docker compose up -d
```

### 平滑升级与常用维护命令

```bash
# 使用一键脚本平滑拉取预构建镜像升级（保留全部账号、历史流量与加密凭据）
curl -fsSL https://raw.githubusercontent.com/Kori1c/ecs-controller/main/install.sh | bash

# 单容器模式无损升级
docker compose pull && docker compose up -d

# 忘记管理员密码时在宿主机重置（需以容器内 ecs-controller 用户执行）
docker exec -it -u ecs-controller ecs-controller ecs-controller reset-password

# 存活与巡检就绪检查（可接入 Uptime Kuma）
curl -fsS http://127.0.0.1:43211/healthz
curl -fsS http://127.0.0.1:43211/readyz
```

---

## 阿里云 RAM 子账号权限配置（可直接复制）

强烈建议**不要使用阿里云主账号 AccessKey**，请前往阿里云控制台创建专用 RAM 子账号并按需授予最小权限：

1. 登录 [阿里云 RAM 访问控制控制台](https://ram.console.aliyun.com/)（国际站同样适用）。
2. 进入 **权限管理 → 权限策略 → 创建权限策略 → 脚本编辑**，复制下方对应 JSON 粘贴保存（例如命名为 `CDTECSControllerPolicy`）。
3. 进入 **身份管理 → 用户 → 创建用户**，勾选 **使用永久 AccessKey 访问**，保存生成的 `AccessKey ID` 与 `AccessKey Secret`。
4. 为该 RAM 用户点击 **添加权限**，勾选刚刚创建的自定义策略 `CDTECSControllerPolicy` 即可在面板中添加并点击「开始检测」验证权限。

### 方案 A：全功能推荐版自定义策略 JSON（直接复制）

> 适用场景：完整使用 **流量监控、自动关机/开机保活、联合换班、4 步无损换 EIP（含共享带宽包自动出入包）、不断电软熔断、在线改带宽、Web VNC、Spot 实例创建/回收自动重建、BSS 余额与账单明细** 全部功能。

```json
{
  "Version": "1",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": [
        "ecs:DescribeRegions",
        "ecs:DescribeZones",
        "ecs:DescribeImages",
        "ecs:DescribeInstanceTypes",
        "ecs:DescribeAvailableResource",
        "ecs:DescribeInstances",
        "ecs:DescribeDisks",
        "ecs:DescribeNetworkInterfaces",
        "ecs:DescribeSecurityGroupAttribute",
        "ecs:DescribeInstanceVncUrl",
        "ecs:StartInstance",
        "ecs:StopInstance",
        "ecs:RebootInstance",
        "ecs:ModifyInstanceNetworkSpec",
        "ecs:AuthorizeSecurityGroup",
        "ecs:AuthorizeSecurityGroupEgress",
        "ecs:RevokeSecurityGroupEgress",
        "ecs:CreateSecurityGroup",
        "ecs:DeleteSecurityGroup",
        "ecs:RunInstances",
        "ecs:DeleteInstance"
      ],
      "Resource": "*"
    },
    {
      "Effect": "Allow",
      "Action": [
        "vpc:DescribeEipAddresses",
        "vpc:AllocateEipAddress",
        "vpc:AssociateEipAddress",
        "vpc:UnassociateEipAddress",
        "vpc:ReleaseEipAddress",
        "vpc:ModifyEipAddressAttribute",
        "vpc:DescribeCommonBandwidthPackages",
        "vpc:AddCommonBandwidthPackageIp",
        "vpc:RemoveCommonBandwidthPackageIp",
        "vpc:DescribeVpcs",
        "vpc:DescribeVSwitches",
        "vpc:CreateVpc",
        "vpc:CreateVSwitch",
        "vpc:DeleteVpc",
        "vpc:DeleteVSwitch"
      ],
      "Resource": "*"
    },
    {
      "Effect": "Allow",
      "Action": [
        "cms:DescribeMetricList",
        "cms:QueryMetricList",
        "cdt:ListCdtInternetTraffic",
        "cdt:GetCdtService"
      ],
      "Resource": "*"
    },
    {
      "Effect": "Allow",
      "Action": [
        "bss:DescribeBillOverview",
        "bss:DescribeCashDetail",
        "bssapi:QueryAccountBalance",
        "bssapi:QueryBillOverview",
        "bssapi:DescribeInstanceBill",
        "bssapi:DescribeSplitItemBill",
        "bssapi:QueryInstanceBill",
        "sts:GetCallerIdentity"
      ],
      "Resource": "*"
    }
  ]
}
```

### 方案 B：极简风控版自定义策略 JSON（仅监控 + 开关机保活/换班，不含买机器/换 IP/删实例）

> 适用场景：机器已经开好，**仅需面板监控 CDT/CMS/账单流量并在超限时自动关机、执行单机保活或存量机器排班换班**，从根源禁止密钥购买新资源或释放实例。

```json
{
  "Version": "1",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": [
        "ecs:DescribeRegions",
        "ecs:DescribeZones",
        "ecs:DescribeInstances",
        "ecs:DescribeDisks",
        "ecs:DescribeNetworkInterfaces",
        "ecs:DescribeSecurityGroupAttribute",
        "ecs:StartInstance",
        "ecs:StopInstance",
        "ecs:RebootInstance"
      ],
      "Resource": "*"
    },
    {
      "Effect": "Allow",
      "Action": [
        "vpc:DescribeEipAddresses",
        "vpc:DescribeCommonBandwidthPackages"
      ],
      "Resource": "*"
    },
    {
      "Effect": "Allow",
      "Action": [
        "cms:DescribeMetricList",
        "cms:QueryMetricList",
        "cdt:ListCdtInternetTraffic",
        "cdt:GetCdtService",
        "bss:DescribeBillOverview",
        "bss:DescribeCashDetail",
        "bssapi:QueryAccountBalance",
        "bssapi:QueryBillOverview",
        "bssapi:DescribeInstanceBill",
        "bssapi:DescribeSplitItemBill",
        "bssapi:QueryInstanceBill",
        "sts:GetCallerIdentity"
      ],
      "Resource": "*"
    }
  ]
}
```

### 方案 C：懒人勾选官方系统策略对照表

若不想创建自定义 JSON，也可直接在 RAM 授权界面搜索勾选以下阿里云官方系统策略：

| 系统策略名称 | 是否必选 | 用途说明 |
| :--- | :---: | :--- |
| `AliyunECSFullAccess` | **必选** | 查询实例、自动关机熔断、开机保活、换班、安全组熔断、创建/释放实例 |
| `AliyunCloudMonitorReadOnlyAccess` | **必选** | 读取云监控 CMS 实例公网出站速率与累计流量 |
| `AliyunCDTReadOnlyAccess` | **必选** | 读取云数据传输 CDT 官方月度流量账本 |
| `AliyunVPCReadOnlyAccess` | **必选**（若已勾 `AliyunVPCFullAccess` 可省） | 查询实例绑定的弹性公网 IP 与共享带宽包属性 |
| `AliyunEIPFullAccess` | 按需（换 IP 必选） | 一键无损更换 EIP、解绑 EIP 软熔断、在线调整 EIP 带宽 |
| `AliyunVPCFullAccess` | 按需（共享带宽包出入包/建机必选） | 将新 EIP 自动移入/移出共享带宽包（`CommonBandwidthPackage`）、自动创建 VPC/交换机 |
| `AliyunBSSReadOnlyAccess` | 按需（查账单必选） | 查询账户余额、月度消费概览与近 7/14/30 天实例账单明细 |
| `AliyunDNSFullAccess` | 按需（仅使用阿里云 DNS 时可选） | 若「域名解析」服务商选择阿里云云解析 DNS 且共用同一把密钥时勾选 |

---

## 使用与判读要点

- **流量池独立保护逻辑**
  - 首页总用量仅作汇总展示；每个流量池独立按 `本池有效用量 ≥ 本池配额 × 熔断百分比` 判定（如 `200 GB × 95% = 190 GB`）。通过 `sts:GetCallerIdentity` 识别同主账号指纹（仅存脱敏指纹），中国内地与非中国内地自动分池；同一主账号下若使用多把 RAM 密钥，可在账号组填写相同的「共享池名称」合并计池，不同阿里云账号切勿合并。
  - 有效用量取本月 **CDT 官方值**、**池内去重 CMS 累计值** 与 **在线探针值** 中的最大值，并对孤立尖峰做二次样本确认；由于阿里云 CDT 无原生硬限额且云端采样有延迟，建议预留 `90%–95%` 余量并配合本地探针使用，不能承诺极端突发下绝对零超额。
- **纯 POSIX 本地探针与共享带宽口径**
  - 在「实例 → 详情 → 本地流量探针」可一键生成安装与卸载命令。若控制台部署在反向代理子路径下，可在「设置 → 采集与费用」填写「面板公网访问地址（`public_url`）」自动生成准确安装命令。
  - 普通独立 EIP 默认选择 **独立 EIP（仅计出站 `tx`）**；加入阿里云共享带宽包的实例可切换为 **共享带宽包（`max(rx, tx)` 双向取大）**，安装脚本支持交互式读取面板当前云端流量作为月中初始校准偏移。
- **4 步无损换 IP 与多域名 DNS 保护**
  - 仅绑定独立弹性公网 IP（按量付费 `PostPaid`）的实例支持一键换 IP（实例固定公网 IP 或包年包月 EIP 会自动拦截提示）。推荐选择 **「先保留旧 IP」**，新 IP 绑定、自动加入原共享带宽包并同步关联域名后，测试满意再点「释放旧 IP」，不满意可一键无损回退原 IP（注意保留未绑定的空置 EIP 期间阿里云会收取少量占压费，测试完请及时释放）。
- **一键打码与安全备份**
  - 右上角「一键打码」使用晶砂图案遮盖所有 IP、密钥编号、实例 ID、域名与备注，适合社区截图交流（截图前仍请留意浏览器地址栏）。
  - 「设置 → 外观与备份」支持导出 Argon2id + SecretBox 加密 `.ecsbkp` 备份文件，以及定时上传至 S3 / WebDAV；跨服务器导入恢复时会自动使用新实例主密钥重加密全部凭据。

---

## 环境变量参考

| 变量名 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `ECS_IMAGE_REPOSITORY` | `docker.io/kori1c/ecs-controller` | 控制器预构建容器镜像仓库 |
| `ECS_IMAGE_TAG` | `sha-<commit>` / `latest` | 控制器容器镜像标签 |
| `ECS_COOKIE_SECURE` | `0` | 全站启用 HTTPS 访问时建议设为 `1` |
| `ECS_SETUP_TOKEN` | 自动随机生成 | 首次部署初始化口令（仅未初始化前生效） |
| `ECS_MONITOR_INTERVAL` | `60` | 后台主巡检周期（秒，最低 `30`），可在面板设置 `0–59` 秒错峰起始偏移 |
| `ECS_TRUSTED_PROXIES` | 内网与回环网段 | 允许解析 `X-Forwarded-*` 头的受信任反向代理 IP/CIDR（逗号分隔） |
| `ECS_UPDATE_DIR` | `/var/lib/ecs-controller/update` | 在线更新状态交换目录（留空则关闭面板在线更新） |

---

## 开发与回归验证

```bash
# Go 静态检查与竞态单测
go vet ./...
go test -race -count=1 ./...

# 前端逻辑与隐私遮罩单测
node --test tests/*.test.cjs

# 多视口无头浏览器隐私泄露与响应式布局测试（需安装 playwright-core 与本地 Chrome）
node tests/browser/privacy.cjs
```

---

## 请喝咖啡

如果这个工具对你有帮助，欢迎支持项目：

<img src="./static/donation-code.jpg" alt="项目赞赏码" width="240">

- USDT-TRC20：`TMBmXngHcKtNo9nLxTCJcGTfNutsbb9rp3`
- USDT-Polygon / BSC / ERC20 / ArbitrumOne：`0x846ad38ed7159aee70b0ebd8ec39ad2d7b32835b`

## 相关链接

- 项目地址：https://github.com/Kori1c/ecs-controller
- 问题反馈：https://github.com/Kori1c/ecs-controller/issues
- 许可证：[MIT](./LICENSE)
