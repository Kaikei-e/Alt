# Docker Disk Space Management

このディレクトリには、Dockerのディスク使用量を自動的に管理するスクリプトが含まれています。

## 概要

Dockerは時間の経過とともに大量のディスクスペースを使用する可能性があります：
- ビルドキャッシュ
- 未使用のイメージ
- 停止したコンテナ

これらのスクリプトは 30 分ごとに不要な物を消し、ディスクの空きが足りない場合（デフォルト: 10% 未満）はより新しい物まで消します。それでも足りなければ失敗し、Alertmanager に `DockerCleanupFailed` を送ります。

## ファイル

- `docker-cleanup.sh` - メインのクリーンアップスクリプト
- `docker-cleanup.service` - systemdサービスファイル
- `docker-cleanup-failed.service` - 失敗を Alertmanager に送る（`OnFailure` から起動）
- `docker-cleanup.timer` - systemdタイマーファイル（定期実行用）
- `update-docker-daemon-config.sh` - Dockerデーモン設定の更新スクリプト

## 使用方法

### 1. 手動でクリーンアップを実行

```bash
# デフォルトの基準（空き 10%）でクリーンアップ
make docker-cleanup

# または直接スクリプトを実行
./scripts/docker-cleanup.sh

# 基準を変えて実行
MIN_FREE_PERCENT=20 ./scripts/docker-cleanup.sh

# 何も消さずに、足りない分と消せる候補だけを見る
./scripts/docker-cleanup.sh --report
```

### 2. 自動クリーンアップを有効化（systemd timer）

```bash
# systemd timerをインストール（30 分ごとに実行）
make docker-cleanup-install

# ステータスを確認
make docker-cleanup-status

# ログを確認
sudo journalctl -u docker-cleanup.service -f
```

### 3. 自動クリーンアップを無効化

```bash
make docker-cleanup-uninstall
```

### 4. 現在のディスク使用量を確認

```bash
make docker-disk-usage
```

## 設定

### 環境変数

- `MIN_FREE_PERCENT` - 残しておくディスクの空き（一般の利用者が使える分。%、デフォルト: 10）
- `DOCKER_ROOT_DIR` - Dockerのルートディレクトリ（デフォルト: `/var/lib/docker`）
- `LOG_FILE` - ログファイルのパス（デフォルト: `/var/log/docker-cleanup.log`）

### Dockerデーモン設定の更新

Dockerデーモンのビルドキャッシュ設定を更新する場合：

```bash
sudo ./scripts/update-docker-daemon-config.sh

# カスタム設定で実行
MAX_BUILD_CACHE_GB=30 KEEP_DURATION=12h sudo ./scripts/update-docker-daemon-config.sh

# Dockerデーモンを再起動
sudo systemctl restart docker
```

## クリーンアップの動作

どちらの場合も、既存のコンテナと compose プロジェクトが使うイメージ、compose のコンテナ、ボリュームは消しません（孤立した buildx の state ボリュームだけは例外）。

- 空きが足りている場合: 24 時間より古い物を消す
- 空きが足りない場合: 6 時間より古い物を消す

消す物は、compose に属さない停止したコンテナ、どのコンテナも使っていないイメージ、ビルドキャッシュ、未使用のネットワークです。

## トラブルシューティング

### ログの確認

```bash
# クリーンアップスクリプトのログ
sudo tail -f /var/log/docker-cleanup.log

# systemdサービスのログ
sudo journalctl -u docker-cleanup.service -f
```

### 手動でのディスク使用量確認

```bash
# Dockerのディスク使用量
docker system df

# 詳細な内訳
docker system df -v

# ファイルシステムの使用量
df -h /var/lib/docker
```

### 問題が発生した場合

1. ログを確認してエラーメッセージを確認
2. Dockerデーモンが正常に動作しているか確認: `sudo systemctl status docker`
3. 手動でクリーンアップを実行して問題を再現
4. `DockerCleanupFailed` が鳴った場合は `./scripts/docker-cleanup.sh --report` で消せる候補を確認

## 定期実行のスケジュール

起動の 5 分後と、その後 30 分ごとに実行されます。

タイマーの設定を変更する場合は、`docker-cleanup.timer`ファイルを編集してください。

