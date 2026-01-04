//go:build windows
// +build windows

package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ============================================================
// 設定
// ============================================================

var (
	sceneIDOn  = getEnvOrDefault("SWITCHBOT_SCENE_ON", "")
	sceneIDOff = getEnvOrDefault("SWITCHBOT_SCENE_OFF", "")
	token      = getEnvOrDefault("SWITCHBOT_TOKEN", "")
	secret     = getEnvOrDefault("SWITCHBOT_SECRET", "")
)

func getEnvOrDefault(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

// ============================================================
// ロガー
// ============================================================

func getLogFileName() string {
	return time.Now().Format("200601") + ".log"
}

var logger *slog.Logger

func init() {
	initLogger()
}

func initLogger() {
	levelStr := getEnvOrDefault("LOG_LEVEL", "INFO")
	var level slog.Level
	switch strings.ToUpper(levelStr) {
	case "DEBUG":
		level = slog.LevelDebug
	case "INFO":
		level = slog.LevelInfo
	case "WARN", "WARNING":
		level = slog.LevelWarn
	case "ERROR":
		level = slog.LevelError
	default:
		level = slog.LevelInfo
	}

	logFile, err := os.OpenFile(getLogFileName(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		logger = slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
		return
	}

	multiWriter := io.MultiWriter(os.Stdout, logFile)
	logger = slog.New(slog.NewTextHandler(multiWriter, &slog.HandlerOptions{Level: level}))
}

// ============================================================
// SwitchBot API
// ============================================================

const switchBotAPIBaseURL = "https://api.switch-bot.com/v1.1"

func turnAudio(on bool) error {
	sceneID := sceneIDOff
	action := "OFF"
	if on {
		sceneID = sceneIDOn
		action = "ON"
	}

	logger.Info("オーディオ切り替え開始", "action", action)

	url := fmt.Sprintf("%s/scenes/%s/execute", switchBotAPIBaseURL, sceneID)
	resp, err := switchBotRequest(url, http.MethodPost, nil)
	if err != nil {
		return fmt.Errorf("SwitchBot API request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("SwitchBot API returned status %d: %s", resp.StatusCode, string(body))
	}

	logger.Info("オーディオ切り替え成功", "action", action)
	return nil
}

func switchBotRequest(url, method string, body io.Reader) (*http.Response, error) {
	nonce := uuid.New().String()
	timestamp := time.Now().UnixMilli()

	data := fmt.Sprintf("%s%d%s", token, timestamp, nonce)
	mac := hmac.New(sha256.New, []byte(secret))
	if _, err := mac.Write([]byte(data)); err != nil {
		return nil, fmt.Errorf("failed to create HMAC signature: %w", err)
	}
	signature := strings.ToUpper(base64.StdEncoding.EncodeToString(mac.Sum(nil)))

	req, err := http.NewRequest(method, url, body)
	if err != nil {
		return nil, fmt.Errorf("failed to create HTTP request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", token)
	req.Header.Set("sign", signature)
	req.Header.Set("nonce", nonce)
	req.Header.Set("t", fmt.Sprintf("%d", timestamp))

	return http.DefaultClient.Do(req)
}

// ============================================================
// イベントハンドラ
// ============================================================

func handlePowerEvent(event PowerEvent) {
	logger.Info("電源イベント受信", "type", event.Type.String(), "source", event.Source)

	switch event.Type {
	case PowerEventStart:
		if err := turnAudio(true); err != nil {
			logger.Error("オーディオON失敗", "error", err)
		}
	case PowerEventShutdown:
		if err := turnAudio(false); err != nil {
			logger.Error("オーディオOFF失敗", "error", err)
		}
	}
}

// ============================================================
// メイン
// ============================================================

func main() {
	logger.Info("=== turn-on-audio 起動 ===")

	// 起動時にオーディオをON
	if err := turnAudio(true); err != nil {
		logger.Error("起動時のオーディオON失敗", "error", err)
	}

	// 電源イベント監視を開始
	watcher := NewPowerEventWatcher()

	// イベントハンドラをgoroutineで実行
	go func() {
		for event := range watcher.Events() {
			handlePowerEvent(event)
		}
	}()

	logger.Info("監視開始")

	// 監視開始（ブロッキング）
	if err := watcher.Start(); err != nil {
		logger.Error("監視エラー", "error", err)
		os.Exit(1)
	}

	logger.Info("=== turn-on-audio 終了 ===")
}
