# turn-on-audio

Windows PC の電源状態に連動して、SwitchBot を使ってオーディオ機器を自動で ON/OFF するツールです。

## 機能

- **PC 起動/スリープ復帰時** → オーディオ機器を ON
- **PC シャットダウン/スリープ時** → オーディオ機器を OFF

以下のイベントを検知します：

| イベント | 検知方法 |
|---------|---------|
| シャットダウン/ログオフ | Windows メッセージ (`WM_QUERYENDSESSION`, `WM_ENDSESSION`) |
| スリープ/復帰 | Windows イベントログ (EventID 506/507) |

## 必要なもの

- Windows PC
- SwitchBot アカウントと API トークン
- SwitchBot で設定済みの「シーン」（オーディオ ON/OFF 用）

## セットアップ

### 1. SwitchBot API の設定

[SwitchBot アプリ](https://www.switch-bot.com/) で以下を準備してください：

1. **シーンの作成**: オーディオを ON にするシーンと OFF にするシーンを作成
2. **API トークンの取得**: アプリの「プロフィール」→「設定」→「アプリバージョン」を10回タップ → 開発者オプションからトークンとシークレットを取得

### 2. 環境変数の設定

以下の環境変数を設定してください：

| 環境変数 | 説明 | 必須 |
|---------|------|------|
| `SWITCHBOT_TOKEN` | SwitchBot API トークン | ✅ |
| `SWITCHBOT_SECRET` | SwitchBot API シークレット | ✅ |
| `SWITCHBOT_SCENE_ON` | オーディオ ON シーンの ID | ✅ |
| `SWITCHBOT_SCENE_OFF` | オーディオ OFF シーンの ID | ✅ |
| `LOG_LEVEL` | ログレベル (`DEBUG`, `INFO`, `WARN`, `ERROR`) | ❌ (デフォルト: `INFO`) |

#### シーン ID の取得方法

```bash
curl -s -X GET "https://api.switch-bot.com/v1.1/scenes" \
  -H "Authorization: YOUR_TOKEN" \
  -H "sign: YOUR_SIGNATURE" \
  -H "nonce: YOUR_NONCE" \
  -H "t: TIMESTAMP"
```

### 3. ビルド

```bash
# Windows 上でビルド
go build -ldflags "-H windowsgui" -o turn-on-audio.exe .

# Linux/macOS からクロスコンパイル
GOOS=windows GOARCH=amd64 go build -ldflags "-H windowsgui" -o turn-on-audio.exe .
```

`-H windowsgui` フラグにより、起動時にコンソールウィンドウが表示されなくなります。

### 4. スタートアップに登録

`turn-on-audio.exe` を以下のフォルダに配置またはショートカットを作成：

```
%APPDATA%\Microsoft\Windows\Start Menu\Programs\Startup
```

または、タスクスケジューラで「ログオン時」に実行するよう設定してください。

## ログ

ログは実行ディレクトリに `YYYYMM.log` 形式で出力されます（例: `202601.log`）。

## ライセンス

MIT License
