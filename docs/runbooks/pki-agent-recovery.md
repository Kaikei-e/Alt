---
title: pki-agent / mTLS cert 期限切れ緊急対応
date: 2026-04-16
tags:
  - runbook
  - mtls
  - pki
  - incident
affected_services:
  - pki-agent
  - alt-backend
  - alt-harvester
  - alt-data-hub
  - alt-notifier
  - alt-butterfly-facade
  - auth-hub
  - pre-processor
  - search-indexer
  - tag-generator
  - recap-worker
  - recap-subworker
  - news-creator
  - rag-orchestrator
  - acolyte-orchestrator
  - tts-speaker
  - knowledge-sovereign
  - recap-evaluator
  - mq-hub
---
# pki-agent / mTLS cert 期限切れ緊急対応

[[000747]] で導入された mTLS leaf ライフサイクルの障害時 runbook。[[000978]] の Wave 4 の 14 親に
tts-speaker（profile `tts`）、knowledge-sovereign、recap-evaluator を加えた **17 親すべてが in-process**
で enroll / renew する。compose の `pki-agent-*` ワークロードは 0 本。本番で
「BFF ログに `certificate has expired`」や「Knowledge Home が空」が出たときの
手順を上から順に実行する。

## Provisioner 構成 (17 in-process parents, 0 sidecars)

17 本すべて in-process であり、同じ cert volume に sidecar を復活させない。
knowledge-sovereign / recap-evaluator も以前の cert-only sidecar
（`pki-agent-knowledge-sovereign` / `pki-agent-recap-evaluator`）を退役し、親プロセスが
cert volume の唯一の writer になった。残存する sidecar コンテナは他と同じく dual writer。
共有 `pki-agent` provisioner は使わない。

tts-speaker は profile `tts` 配下なので、通常の `up`（profile 指定なし）では起動せず
Prometheus の `:9110` scrape 対象にも入らない。下記の operator maps / ループには含めるが、
profile を有効にしていないホストでは `missing` と出るのが正常。

| Provisioner | 用途 | 使用者 |
|---|---|---|
| `pki-agent-<subject>` | 平常運用。17 parent の in-process enrollment | 下記 17 subject |
| `bootstrap` | **緊急時フォールバックのみ** (provisioner が壊れたとき) | 本 runbook Step 3 の手動発行 |

`step_ca_root_password` は step-ca / bootstrap 専用。workload 親プロセスには
載せない。TLS は fail-closed。cleartext に落とす経路は無い。

### Operator-created secret files (do not commit)

Cutover **前**にホストへ 17 ファイルを作る。中身は repo に置かない。
`compose/base.yaml` の `file:` は欠落で fail-fast する。

| Host file | In-container secret | Parent |
|---|---|---|
| `secrets/pki-agent-alt-backend-jwk.txt` | `/run/secrets/pki-agent-alt-backend-jwk` | alt-backend |
| `secrets/pki-agent-alt-harvester-jwk.txt` | `/run/secrets/pki-agent-alt-harvester-jwk` | alt-harvester |
| `secrets/pki-agent-alt-data-hub-jwk.txt` | `/run/secrets/pki-agent-alt-data-hub-jwk` | alt-data-hub |
| `secrets/pki-agent-alt-notifier-jwk.txt` | `/run/secrets/pki-agent-alt-notifier-jwk` | alt-notifier |
| `secrets/pki-agent-alt-butterfly-facade-jwk.txt` | `/run/secrets/pki-agent-alt-butterfly-facade-jwk` | alt-butterfly-facade |
| `secrets/pki-agent-auth-hub-jwk.txt` | `/run/secrets/pki-agent-auth-hub-jwk` | auth-hub |
| `secrets/pki-agent-search-indexer-jwk.txt` | `/run/secrets/pki-agent-search-indexer-jwk` | search-indexer |
| `secrets/pki-agent-rag-orchestrator-jwk.txt` | `/run/secrets/pki-agent-rag-orchestrator-jwk` | rag-orchestrator |
| `secrets/pki-agent-pre-processor-jwk.txt` | `/run/secrets/pki-agent-pre-processor-jwk` | pre-processor |
| `secrets/pki-agent-tag-generator-jwk.txt` | `/run/secrets/pki-agent-tag-generator-jwk` | tag-generator |
| `secrets/pki-agent-recap-worker-jwk.txt` | `/run/secrets/pki-agent-recap-worker-jwk` | recap-worker |
| `secrets/pki-agent-acolyte-orchestrator-jwk.txt` | `/run/secrets/pki-agent-acolyte-orchestrator-jwk` | acolyte-orchestrator |
| `secrets/pki-agent-recap-subworker-jwk.txt` | `/run/secrets/pki-agent-recap-subworker-jwk` | recap-subworker |
| `secrets/pki-agent-news-creator-jwk.txt` | `/run/secrets/pki-agent-news-creator-jwk` | news-creator |
| `secrets/pki-agent-tts-speaker-jwk.txt` | `/run/secrets/pki-agent-tts-speaker-jwk` | tts-speaker |
| `secrets/pki-agent-knowledge-sovereign-jwk.txt` | `/run/secrets/pki-agent-knowledge-sovereign-jwk` | knowledge-sovereign |
| `secrets/pki-agent-recap-evaluator-jwk.txt` | `/run/secrets/pki-agent-recap-evaluator-jwk` | recap-evaluator |
| `secrets/pki-agent-mq-hub-jwk.txt` | `/run/secrets/pki-agent-mq-hub-jwk` | mq-hub |

Bootstrap が新規に作るファイルは `0644`（canonical store の他ファイルと同じ。compose は file secret をホストの mode のまま mount し、nonroot の親がそれを読む）。既存ファイルの mode は bootstrap が変えない。`0400` になるのは step-ca コンテナ内へコピーした provisioner password だけ。Bootstrap 順:

1. step-ca が healthy
2. `bash pki-agent/scripts/bootstrap-pki-provisioner.sh`（冪等。SUBJECTS ごとに subject-scoped JWK provisioner を足し、欠落している `secrets/pki-agent-<subject>-jwk.txt` を作る）
3. `bash pki-agent/scripts/verify-cn-allowlist.sh`
4. **新イメージ + 17 JWK ファイル + 17 provisioner を compose より先に**用意する。旧 sidecar compose のまま新イメージを載せても `PKI_ENROLLMENT` 未設定なら disabled で待つが、最終 compose は sidecar が無い

### Rolling compatibility — old images + new compose is unsafe

新 compose は 17 本すべての pki-agent sidecar を消して親に enroll させる。
in-process PKI を持たない **old image** はその env を無視し、sidecar も
いないので cert writer がゼロになる。平文に落とす経路は無い。この組み合わせは
unsafe。

**Deploy order:** new images + 17 JWK files + subject-scoped provisioners **before** compose.

**Rollback stop:** restore sidecars/compose **before** old images。イメージを先に戻すと、新 compose のまま old binary が走り enroll しない。
sidecar と in-process 親を同じ cert volume に同時に載せない（dual writer）。

`docker compose up --remove-orphans` は orphan 削除が親 recreate より
先に終わることを保証しない（同じコマンド内の dual-writer 窓）。
Forward cutover / recovery は下の `retire_alt_pki_agent_leftovers` で
project=`alt` の `pki-agent-*` だけ stop+rm し、docker ps が 0 件になって
から親を `up` する。Prometheus は pki-agent `:9510` を scrape しないので
leftover 検知には使わない。

Rollback では **先に** sidecar 時代の compose で target sidecar を戻し、
**そのあと** 同じ SHA の old parent image。restore の後に retirement sweep を走らせない
（戻した sidecar を消してしまう）。

イメージ pin は SHA-aligned な [[deploy]] / alt-deploy に委譲する。HEAD の親イメージのまま
`docker compose … up -d`（サービス未指定）してはならない。mixed-mode SHA では一部親が
既に `PKI_ENROLLMENT=enabled` なので、現行イメージで全スタック recreate すると writer が二重になる。

```bash
# rollback: sidecar 時代の SHA に compose と親イメージを揃える。
# イメージ pin は SHA-aligned な alt-deploy / docs/runbooks/deploy.md。
# retire_alt_pki_agent_leftovers は呼ぶな。
#
# Phase A — restore sidecar-era compose only. Do not load old parent
# images yet. Start only pki-agent-* (--no-deps). Parents stay stopped or
# on the current enrollment images until sidecars exist.
git checkout <sidecar-era-SHA> -- compose/
mapfile -t PKI_SIDECARS < <(docker compose -f compose/compose.yaml config --services | grep '^pki-agent-')
docker compose -f compose/compose.yaml -p alt up -d --no-deps "${PKI_SIDECARS[@]}"
# Phase B — recreate parents from the SAME sidecar-era SHA (alt-deploy
# image pin). Never whole-stack `up -d` on HEAD images.
```

許可される east-west subject + `localhost`:

| subject | 備考 |
|---|---|
| `alt-backend` | ユーザ向け API |
| `alt-harvester` | [[000954]] で追加。定期ジョブ側。mTLS **クライアント**（outbox-worker → rag-orchestrator、全ジョブ → alt-data-hub:9443） |
| `alt-data-hub` | [[000954]] で追加。データプレーン。mTLS **サーバ**（`:9443` が唯一のリスナー、publish ゼロ） |
| `alt-notifier` | Web Push dispatcher。mTLS **クライアント**（alt-data-hub:9443） |
| `alt-butterfly-facade` | BFF |
| `auth-hub` | |
| `pre-processor` | |
| `search-indexer` | |
| `tag-generator` | Wave 4 in-process mTLS (:9443 in the parent); chown uid `1000` |
| `recap-worker` | cert の chown uid が `999` |
| `recap-subworker` | Wave 4 in-process mTLS; chown uid `999` |
| `news-creator` | Wave 4 in-process mTLS; chown uid `1000` |
| `rag-orchestrator` | |
| `acolyte-orchestrator` | Wave 4 in-process mTLS (:9443 in the parent); chown uid `1000` |
| `tts-speaker` | Wave 4 in-process mTLS (:9443 in the parent); chown uid `1000`; profile `tts` |
| `knowledge-sovereign` | in-process enrollment（auth-hub introspection の mTLS client）; chown uid `65532` |
| `recap-evaluator` | in-process enrollment（news-creator :9443 への outbound mTLS client）; chown uid `65533` |
| `mq-hub` | in-process enrollment（`:9443` mTLS listener）; chown uid `1000` |

これ以外の CN は `step ca certificate` 段階で `not allowed` と拒否される。
正本は `pki-agent/scripts/bootstrap-pki-provisioner.sh` の `SUBJECTS`
（`verify-cn-allowlist.sh` の `EXPECTED_CNS` と lockstep）。

> **新サービスを足すときは CN allowlist が先**。allowlist に無い CN では leaf を
> 発行できず、親の in-process enrollment が fail-fast し、`depends_on`
> step-ca-bootstrap 待ちのままスタックが揃わない。

フレッシュ install や step-ca volume 再作成後は、次のコマンドで provisioner と
policy を復元する (冪等):

```bash
bash pki-agent/scripts/bootstrap-pki-provisioner.sh
```

検証のみを走らせるなら:

```bash
bash pki-agent/scripts/verify-cn-allowlist.sh
```

### Operator maps (copy into the shell first)

正本は compose の 17 cert volume と各親 `pre_start` の runtime UID
（Go distroless `65532` / Python appuser `1000` / recap `999` / recap-evaluator `65533`）。
以降の Step はこれらの配列がカレントシェルにある前提。0400 の key は
この UID の所有者でなければ親が読めない。

```bash
SUBJECTS=(
  alt-backend alt-harvester alt-data-hub alt-notifier
  alt-butterfly-facade auth-hub pre-processor search-indexer
  tag-generator recap-worker recap-subworker news-creator
  rag-orchestrator acolyte-orchestrator tts-speaker
  knowledge-sovereign recap-evaluator mq-hub
)

# docker volume 名 = compose project `alt` + compose volume
declare -A CERT_VOLUME=(
  [alt-backend]=alt_alt_backend_certs
  [alt-harvester]=alt_alt_harvester_certs
  [alt-data-hub]=alt_alt_data_hub_certs
  [alt-notifier]=alt_alt_notifier_certs
  [alt-butterfly-facade]=alt_alt_butterfly_facade_certs
  [auth-hub]=alt_auth_hub_certs
  [pre-processor]=alt_pre_processor_certs
  [search-indexer]=alt_search_indexer_certs
  [tag-generator]=alt_tag_generator_certs
  [recap-worker]=alt_recap_worker_certs
  [recap-subworker]=alt_recap_subworker_certs
  [news-creator]=alt_news_creator_certs
  [rag-orchestrator]=alt_rag_orchestrator_certs
  [acolyte-orchestrator]=alt_acolyte_orchestrator_certs
  [tts-speaker]=alt_tts_speaker_certs
  [knowledge-sovereign]=alt_knowledge_sovereign_certs
  [recap-evaluator]=alt_recap_evaluator_certs
  [mq-hub]=alt_mq_hub_certs
)

declare -A CERT_UID=(
  [alt-backend]=65532
  [alt-harvester]=65532
  [alt-data-hub]=65532
  [alt-notifier]=65532
  [alt-butterfly-facade]=65532
  [auth-hub]=65532
  [pre-processor]=65532
  [search-indexer]=65532
  [tag-generator]=1000
  [recap-worker]=999
  [recap-subworker]=999
  [news-creator]=1000
  [rag-orchestrator]=65532
  [acolyte-orchestrator]=1000
  [tts-speaker]=1000
  [knowledge-sovereign]=65532
  [recap-evaluator]=65533
  [mq-hub]=1000
)
```

### Forward-only sidecar retirement (copy into the shell first)

17 親の workload sidecar は **0** が正しい。
`com.docker.compose.project=alt` かつ compose service が
`pki-agent-` で始まるコンテナはすべて stop+rm する（旧
`pki-agent-knowledge-sovereign` / `pki-agent-recap-evaluator` も例外ではない）。
他 project・非 pki サービスは触らない。**Forward cutover / recovery だけ。
rollback restore の後には走らせない。**

正本は `scripts/retire-alt-pki-agent-leftovers.sh`（`scripts/deploy.sh` が
親 `up` の前に呼ぶ）。`matching pki-agent=0` は fresh install ではない:

- project=`alt` のアンカー（親 / step-ca など）が見えて旧 sidecar が 0 → steady no-op
- project=`alt` コンテナが **1 件も見えない** → Docker context / rootless の取り違えを疑う。親 `up` を拒否する。本当に空のホストだけ `ALT_ACK_FRESH_INSTALL=1`
- service ラベル欠落 / 不正 → fail closed。ACK では救わない

```bash
# Canonical: scripts/retire-alt-pki-agent-leftovers.sh
# First install on a host that has never run project=alt:
#   ALT_ACK_FRESH_INSTALL=1 ./scripts/deploy.sh production
retire_alt_pki_agent_leftovers() {
  local -a ids=()
  local cid svc leftovers line
  local anchors=0
  local total=0
  while IFS= read -r line || [ -n "$line" ]; do
    [ -n "$line" ] || continue
    cid="${line%%$'\t'*}"
    svc="${line#*$'\t'}"
    if [ -z "$cid" ] || [ "$cid" = "$line" ] || [ -z "$svc" ]; then
      echo "malformed or missing com.docker.compose.service label. Fail closed." >&2
      exit 1
    fi
    total=$((total + 1))
    echo "project=alt id=${cid} service=${svc}"
    case "$svc" in
      pki-agent-*) ids+=("$cid") ;;
      *) anchors=$((anchors + 1)) ;;
    esac
  done < <(docker ps -a \
    --filter 'label=com.docker.compose.project=alt' \
    --format '{{.ID}}\t{{.Label "com.docker.compose.service"}}')
  if [ "$total" -eq 0 ]; then
    if [ "${ALT_ACK_FRESH_INSTALL:-}" = "1" ]; then
      echo "visible=0 pki-agent=0; ALT_ACK_FRESH_INSTALL=1 (genuinely empty host)"
    else
      echo "no project=alt containers visible. matching pki-agent=0 is not a fresh install (wrong Docker context / rootless). Set ALT_ACK_FRESH_INSTALL=1 only if this host has never run project=alt." >&2
      exit 1
    fi
  elif [ "${#ids[@]}" -gt 0 ]; then
    docker stop -- "${ids[@]}"
    docker rm -f -- "${ids[@]}"
  fi
  leftovers=$(docker ps \
    --filter 'label=com.docker.compose.project=alt' \
    --format '{{.ID}}\t{{.Label "com.docker.compose.service"}}' \
    | awk -F '\t' '$2 ~ /^pki-agent-/ { print }')
  if [ -n "$leftovers" ]; then
    echo "pki-agent leftovers still running in project alt (dual writers). Refuse parent recreate." >&2
    printf '%s\n' "$leftovers" >&2
    exit 1
  fi
}
```

## 症状からの分岐

| 症状 | 最初に見る場所 |
|---|---|
| BFF 経由の任意 RPC が `tls: failed to verify certificate: x509: certificate has expired` | `docker logs alt-<subject>-1`（親の in-process enrollment） |
| leftover pki-agent が up / `PkiAgentFleetIncomplete` | `docker ps` + `label=com.docker.compose.project=alt` かつ service `pki-agent-*` — 0 件が正常。Prometheus の pki-agent scrape には頼らない（`:9510` job は無い） |
| Prometheus `PkiEnrollmentCertExpirySoon` / `PkiEnrollmentWorkloadMetricsAbsent` | 親の ops `:9110`（scrape は tts-speaker を除く 16 親）: `docker logs alt-<subject>-1` |
| Prometheus `PkiEnrollmentRenewalFailing` | step-ca が健全か、subject-scoped JWK provisioner 衝突か |
| Prometheus `TlsHandshakeCertDivergesFromReported` (ticket) | ハンドシェイクで提示される期限と、サービスが報告する期限が食い違っている。再作成の前に、(1) `pki_enrollment_healthy` が 1 で `PkiEnrollmentRenewalFailing` などの発行失敗アラートが鳴っていないこと、(2) compose 上で listener が読む証明書パスと報告側の `CERT_PATH` が一致していること（`scripts/tests/test-tls-handshake-probe.py` が見ている表）、(3) ホストの時計が戻っていないこと、を確認する。それでも提示だけが古ければ、対象の親だけを `docker compose -f compose/compose.yaml -p alt up -d --no-deps --force-recreate <subject>` で再作成する（Step 4） |
| Prometheus `TlsHandshakeCertExpirySoon` (page) | ディスク側が直近 2 分に残り 4 時間以上と報告しているときだけ鳴る、「提示だけが期限切れ間近」。上の乖離と同じ確認のあと、対象の親を `--no-deps` 付きで単独再作成する。ディスク側も短い場合は `PkiEnrollmentCertExpirySoon` が、ディスク側の系列が無い（サービス停止）場合は `PkiEnrollmentOpsDown` が担当する。期限到達の約 5 分後に `TlsHandshakeListenerFailing` が加わり、こちらは最後に成功した probe から約 1 時間後に解消通知が届く（その時点でも `TlsHandshakeListenerFailing` は鳴り続ける） |
| Prometheus `TlsHandshakeListenerFailing` (page) | 発行状態が健全と報告しているサービスの listener がハンドシェイクできない（プロセスは生きている）。listener 側の故障。`description` に失敗している instance が並ぶ。`docker compose -f compose/compose.yaml -p alt logs <service>` と listener の起動状態、listener が読む証明書パス（乖離の行の (2)）を確認する。サービス丸ごとの停止なら `PkiEnrollmentOpsDown`、ディスク上の証明書が期限切れ・破損なら `PkiEnrollmentCertExpired` が別に鳴り、この page は出ない。listener を環境変数で閉じたときは、probe 対象（`prometheus.yml` の `tls-handshake`、ルールの 12、契約テスト）からも外す。外さないとこの page が鳴り続ける |
| Prometheus `TlsHandshakeCanaryFailing` (ticket) | prober（trust bundle `/trust/ca-bundle.pem`、設定、ネットワーク）か step-ca の故障。canary が直近 3 分のあいだ 1 回も成功していない間は `TlsHandshakeListenerFailing` は出ず、step-ca の復旧から約 5 分後に出る。step-ca の停止そのものを直接 page するルールは無く、既存の `PkiEnrollmentRenewalFailing` に現れる。listener の健全性は `docker compose -f compose/compose.yaml -p alt logs <service>` で別途確かめる。`blackbox-exporter` の healthcheck、`up{job="tls-handshake-canary"}`、step-ca の healthcheck の順に見る |
| Prometheus `TlsHandshakeProberDown` / `TlsHandshakeProbeScrapeFailing` / `TlsHandshakeProbeFleetIncomplete` / `TlsHandshakeProbeNoExpiry` / `TlsHandshakeReportedCertMissing` (ticket) | probe 側が結果を出せていない、または結合相手（`pki_enrollment_*`）が無い。prober 停止なら ProberDown と FleetIncomplete の 2 本が鳴る。`tls-handshake` job の target 12 本と報告側の系列を確認する。有効化手順は `observability-config-reload.md` §2.4 |

prober（`blackbox-exporter`）の IP から毎分届く「クライアント証明書なし」のハンドシェイクエラーは、probe の仕様による正常なログである（クライアント認証を要求する Go の listener に出る）。

## Step 1: ステート把握

```bash
docker ps -a \
  --filter 'label=com.docker.compose.project=alt' \
  --format '{{.Names}}\t{{.Label "com.docker.compose.service"}}\t{{.Status}}' \
  | awk -F '\t' '$2 ~ /^pki-agent-/'
# leftover 検知は project+service ラベル。Prometheus は pki-agent を scrape しない。
docker run --rm --network alt_alt-network busybox:1.37 \
  wget -qO- 'http://prometheus:9090/api/v1/query?query=pki_enrollment_cert_remaining_seconds' \
  | python3 -c "import json,sys;d=json.load(sys.stdin);[print(r['metric']['subject'], round(float(r['value'][1])/3600,2),'h') for r in d['data']['result']]"
```

残時間が負値または極端に小さい `subject` が復旧対象。値はすべて
sidecar ではなく親の ops `:9110` の `pki_enrollment_*`。

## Step 2: 親プロセスの enrollment ログで原因特定

```bash
docker logs alt-<subject>-1 --tail 50
```

- enroll / tick failed + CA rejected → step-ca の allowlist に CN が無い、もしくは
  subject-scoped provisioner 設定ミス。次の Step 3 へ
- CA unreachable → step-ca コンテナ or ネットワーク障害。
  `docker logs alt-step-ca-1` を確認
- `pki_enrollment_disabled` のまま → 新 compose なのに old image。Rollback stop を見よ

## Step 3: 緊急 cert 再発行 (in-process enrollment が動かない場合のフォールバック)

pki-agent が復旧不能な場合、旧 shell 経路で一時的に発行する。compose 履歴から復元:

```bash
# Operator maps の SUBJECTS / CERT_UID / CERT_VOLUME を copy 済み前提
subject=<subject>   # 例: recap-worker
uid="${CERT_UID[$subject]:?unknown subject}"
vol="${CERT_VOLUME[$subject]:?unknown subject}"

# 対象ボリュームから期限切れ cert を消す
docker run --rm -v "$vol":/c alpine rm -f /c/svc-cert.pem /c/svc-key.pem

# step-cli で直接発行。chown は親の runtime UID（blanket 65532 禁止）
docker run --rm --network alt_alt-network \
  -e SUBJECT="$subject" -e CERT_UID="$uid" \
  -v "$vol":/certs \
  -v alt_pki_trust_bundle:/trust:ro \
  -v "$PWD/secrets/step_ca_root_password.txt:/run/secrets/step_ca_root_password:ro" \
  smallstep/step-ca:0.30.2 sh -c '
    TOKEN=$(step ca token "$SUBJECT" --san "$SUBJECT" --san localhost \
      --ca-url https://step-ca:9000 --root /trust/ca-bundle.pem \
      --provisioner bootstrap \
      --password-file /run/secrets/step_ca_root_password)
    step ca certificate "$SUBJECT" /certs/svc-cert.pem /certs/svc-key.pem \
      --ca-url https://step-ca:9000 --root /trust/ca-bundle.pem \
      --token "$TOKEN" --force
    chown "$CERT_UID:$CERT_UID" /certs/svc-cert.pem /certs/svc-key.pem
    chmod 0444 /certs/svc-cert.pem && chmod 0400 /certs/svc-key.pem
  '
```

発行後、consumer service は `auth-hub/tlsutil/tlsutil.go` の certReloader が mtime を
見て自動リロードする (再起動不要)。

## Step 4: in-process 親を force-recreate（17 親に sidecar は無い）

```bash
# Operator maps + retire_alt_pki_agent_leftovers を copy 済み前提
retire_alt_pki_agent_leftovers

docker compose -f compose/compose.yaml -p alt \
  up -d --no-deps --force-recreate <subject>
docker logs alt-<subject>-1 --tail 20
```

`pki_enrollment_enabled` と `pki_enrollment_healthy 1` を確認できれば復旧。
pki-agent sidecar を再宣言して dual writer にしない。

## Step 5: 全 17 subject で健全性確認

17 親の旧 sidecar fleet は 0。in-process ops `:9110` を確認する
（profile `tts` を有効にしていないホストでは tts-speaker が `missing` になる）。

```bash
# distroless 親に wget は無い。Compose DNS で :9110 を toolbox から叩く。
for s in "${SUBJECTS[@]}"; do
  echo -n "$s: "
  docker run --rm --network alt_alt-network busybox:1.37 \
    wget -qO- "http://${s}:9110/metrics" \
    | grep pki_enrollment_healthy || echo missing
done
```

`pki_enrollment_healthy{subject="..."} 1` なら完了。

## Step 6: 事後

- 障害の事象を新しい ADR または postmortem として評価する。[[000747]] の Decision は編集しない（immutable）。新規は [[alt-adr-writer]] / [[postmortem-writer]]
- Postmortem が必要なら [[postmortem-writer]]

## 全サービス一括復旧 (2026-04-15 と同種の複数期限切れ)

```bash
# 0. leftover sidecar は dual writer。Prometheus scrape には頼らない。
#    compose up --remove-orphans では順序が保証されない。
retire_alt_pki_agent_leftovers

# 1. 期限切れを全 volume から削除 (CERT_VOLUME は compose 17 本の正本)
for v in "${CERT_VOLUME[@]}"; do
  docker run --rm -v "$v:/c" alpine rm -f /c/svc-cert.pem /c/svc-key.pem
done

# 2. in-process 親を force-recreate（旧 sidecar は 0。dual writer 禁止）。
#    名指しした service は profile が無効でも起動されるので、有効な profile に
#    入っている親だけに絞る（profile `tts` を有効にしていないホストで
#    tts-speaker を立ち上げない）。
mapfile -t ENABLED < <(docker compose -f compose/compose.yaml -p alt config --services)
ACTIVE_SUBJECTS=()
for s in "${SUBJECTS[@]}"; do
  printf '%s\n' "${ENABLED[@]}" | grep -qxF "$s" && ACTIVE_SUBJECTS+=("$s")
done
docker compose -f compose/compose.yaml -p alt up -d --force-recreate \
  "${ACTIVE_SUBJECTS[@]}"

# 3. 消費側 restart (Go サービスは certReloader で不要だが安全側)
#    alt-data-hub を先に立てる: alt-backend / alt-harvester / 各 worker は
#    alt-data-hub:9443 を叩くので、逆順だと接続エラーのリトライで騒がしくなる。
docker compose -f compose/compose.yaml -p alt restart alt-data-hub
CONSUMERS=()
for s in "${ACTIVE_SUBJECTS[@]}"; do
  [ "$s" = alt-data-hub ] || CONSUMERS+=("$s")
done
docker compose -f compose/compose.yaml -p alt restart "${CONSUMERS[@]}"

# 4. 検証: BFF から cert expired エラーが消えたか
docker logs alt-alt-butterfly-facade-1 --since 1m 2>&1 | grep -c "certificate has expired"
# -> 0 が期待値

# 5. データプレーン側も見る: alt-data-hub の leaf が腐ると peer allowlist 検証が
#    通らず、consumer 側は「接続できるが全 RPC が TLS エラー」になる。
docker logs alt-alt-data-hub-1 --since 1m 2>&1 | grep -ci "tls\|certificate"
```

## Revoking a service certificate

leaf と key が複製された疑いがあるとき（バックアップ・ログ・ボリュームの流出など）に使う。
leaf の更新は現行 leaf を提示する `/rekey` で行われるため、複製を持つ側も有効期限（24h）まで
更新を繰り返せる。step-ca は失効済み serial の更新を拒否するので、serial を失効させれば
複製側の更新は止まる。leaf 自体は期限（最大 24h）まで接続先で受理されうる点に注意する
（CRL/OCSP を接続先で検査する仕組みは無い）。

前提: step-ca の `ca.json` に `db` セクションがあること（無いと失効を記録できない）。
`bash pki-agent/scripts/bootstrap-pki-provisioner.sh` は db が無いと失敗する。

### 既存環境で bootstrap を再実行する前に

bootstrap は provisioner ごとに明示的な leaf 期間（default 24h / max 24h）を設定するようになった。
これは現行の step-ca 既定値と同じなので、`ca.json` の global claims に他の値を設定していない
場合に限り挙動が変わらない。再実行前に既存の設定を確認する。

```bash
docker exec -u 0 alt-step-ca-1 jq '.authority.claims, [.authority.provisioners[] | {name, claims}]' /home/step/config/ca.json
```

global claims に 24h 以外の値がある、または provisioner 個別の claims がある場合は、
その値を保つかどうかを決めてから実行する。最初の再実行は全 provisioner を 1 回ずつ update し、
その後 step-ca へ SIGHUP を送る。2 回目以降は何もしない。

### 確認済みの点と、実行前に確認する点

ソース（step-ca v0.30.2）から確認済み:
- 更新（renew / rekey）の認可で失効済み serial は拒否される（`authorizeRenew` が
  `certificate has been revoked` の Unauthorized を返す）。
- DB が無い CA での失効は `no persistence layer configured` で失敗する。

未確認（ピン留めした CLI / CA に対して運用者が先に確認する）:
- `step ca revoke` の引数形式（serial を 10 進で渡すか、`--reasonCode` の値）:
  `docker exec alt-step-ca-1 step ca revoke --help`
- bootstrap provisioner で失効 token を取れるか、提示するフラグ名:
  `docker exec alt-step-ca-1 step ca token --help`
- 更新拒否時の HTTP status と CLI 上の表示（下記は 401 と上記文言を想定）。
- `step ca renew --force` で再現できるか: `docker exec alt-step-ca-1 step ca renew --help`

```bash
# 1. 失効させる leaf の serial を控える（親の cert volume 内の svc-cert.pem から）
openssl x509 -in <svc-cert.pem のコピー> -noout -serial -enddate
# serial は 16 進。10 進が必要かどうかは revoke --help で確認してから変換する
printf '%d\n' 0x<SERIAL>

# 2. step-ca コンテナ内で失効（bootstrap provisioner で token を取る）
docker exec -u 0 alt-step-ca-1 step ca revoke <serial> \
  --ca-url https://localhost:9000 --root /home/step/certs/root_ca.crt \
  --provisioner bootstrap \
  --provisioner-password-file /run/secrets/step_ca_root_password \
  --reason "key compromise" --reasonCode 1
```

更新が拒否されることの確認: 該当 leaf と key を使い、複製側から `/rekey` を呼ぶ
（または `step ca renew --force <cert> <key>`）。拒否されれば失効が効いている。
CA ログに `certificate has been revoked` が出るはず:
`docker compose -f compose/compose.yaml -p alt logs step-ca --tail 50`。

サービスの再 enroll: 正規の親プロセスは更新に失敗すると失効済み leaf のままになるので、
cert volume 上の `svc-cert.pem` / `svc-key.pem` を再 enroll で置き換える。
Step 4 の手順で該当親だけ `--force-recreate` し、expired 扱いではなく ENROLL 経路
（新しい OTT と新しい key）で発行させる必要がある場合は、先に cert と key を退避して
削除してから再作成する。復旧後は `pki_enrollment_healthy{subject="..."} 1` を確認する。
複製された key で署名された旧 leaf は有効期限まで残るので、疑いが強い場合は
provisioner の JWK password も再生成する（`secrets/pki-agent-<subject>-jwk.txt`）。

## よくある落とし穴

- **`--force-recreate` an in-process parent does not require a pki-agent cascade.** Inbound TLS terminates in the parent. Its old sidecar must be absent, Sovereign and Evaluator included. `scripts/cascade-pki-sidecars.sh` is a retired tombstone — do not invoke it.
- **`up --remove-orphans` を leftover 掃除だと思わない**: 親を enable / recreate する前に `retire_alt_pki_agent_leftovers` を走らせる。project=`alt` の `pki-agent-*` をすべて stop+rm し、docker ps が 0 件であることを確認する。`matching pki-agent=0` は fresh install ではない。本当に空のホストだけ `ALT_ACK_FRESH_INSTALL=1`。Prometheus scrape に頼らず、rollback restore の後に sweep しない。
- **chown uid の取り違え**: `CERT_UID` を使う。recap-worker / recap-subworker は `999`、Python appuser 系 (tag-generator, acolyte-orchestrator, news-creator, tts-speaker) は `1000`、recap-evaluator は `65533`、Go distroless 系 (knowledge-sovereign 含む) は `65532`。blanket `65532` のままだと 0400 の key を uid 999/1000/65533 の親が読めない（各親の `pre_start` chown）
- **step-ca の provisioner password ファイル**: `secrets/step_ca_root_password.txt` は
  Git に追跡されていない (secrets/.gitignore で守られている)。復旧直後の host で
  見つからない場合は 1Password / secrets backup から復元
