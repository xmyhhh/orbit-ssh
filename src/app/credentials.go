package app

import (
	"encoding/json"
	"errors"
	"fmt"

	"orbitssh/src/platform"
)

// Keep the endpoint binding inside the encrypted vault record. Editing a host's
// address, port or username must never send its old password to another login.
type passwordCredential struct {
	Address  string `json:"address"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
}

func (a *App) savedPassword(host Host) (string, error) {
	value, err := a.getLoginPassword(host.ID)
	if errors.Is(err, platform.ErrCredentialNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("无法读取保存的密码，请解锁系统凭据库或手动输入密码：%w", err)
	}
	var saved passwordCredential
	if json.Unmarshal([]byte(value), &saved) != nil {
		return "", errors.New("保存的密码记录无法读取，请重新输入密码")
	}
	if saved.Address != host.Address || saved.Port != host.Port || saved.Username != host.Username {
		return "", nil
	}
	return saved.Password, nil
}

// savedPasswordBlockedError explains why an AI connection was refused instead
// of falling back to the OS credential store. The saved password itself is
// never included.
func savedPasswordBlockedError(host Host, jump bool) error {
	target := "这台主机"
	if jump {
		target = "跳板机 " + host.Name
	}
	return fmt.Errorf("SAVED_PASSWORD_BLOCKED|%s 保存了登录密码，但 AI 连接默认不能使用已保存密码；请在 connect_host 中传入仅本次使用的 password，或改用密钥/Agent 登录。可在偏好设置的“AI 连接”中允许 AI 使用已保存密码", target)
}

// Expose only presence to the WebView; saved passwords stay in the Go backend.
func (a *App) HasSavedPassword(hostID string) (bool, error) {
	if err := a.ready(); err != nil {
		return false, err
	}
	host, err := a.store.host(hostID)
	if err != nil {
		return false, err
	}
	if host.AuthType != "password" {
		return false, nil
	}
	password, err := a.savedPassword(host)
	return password != "", err
}

func (a *App) SavePassword(hostID, password string) error {
	if err := a.ready(); err != nil {
		return err
	}
	host, err := a.store.host(hostID)
	if err != nil {
		return err
	}
	if host.AuthType != "password" {
		return errors.New("只有密码登录可以保存登录密码")
	}
	if password == "" {
		return errors.New("不能保存空密码")
	}
	value, err := json.Marshal(passwordCredential{Address: host.Address, Port: host.Port, Username: host.Username, Password: password})
	if err != nil {
		return err
	}
	if err = a.setLoginPassword(hostID, string(value)); err != nil {
		return fmt.Errorf("保存密码失败：%w", err)
	}
	return nil
}

func (a *App) ForgetPassword(hostID string) error {
	if err := a.ready(); err != nil {
		return err
	}
	err := a.deleteLoginPassword(hostID)
	if errors.Is(err, platform.ErrCredentialNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("清除保存的密码失败：%w", err)
	}
	return nil
}

// The OS credential store holds secrets. Workspace JSON contains only metadata.
func (a *App) SaveKeyPassphrase(hostID, passphrase string) error {
	if err := a.ready(); err != nil {
		return err
	}
	host, err := a.store.host(hostID)
	if err != nil {
		return err
	}
	if host.AuthType != "key" {
		return errors.New("只有私钥登录可以保存私钥口令")
	}
	if passphrase == "" {
		return nil
	}
	if err = a.setKeyPassphrase(hostID, passphrase); err != nil {
		return fmt.Errorf("保存私钥口令失败：%w", err)
	}
	return nil
}

func (a *App) ForgetKeyPassphrase(hostID string) error {
	if err := a.ready(); err != nil {
		return err
	}
	err := a.deleteKeyPassphrase(hostID)
	if errors.Is(err, platform.ErrCredentialNotFound) {
		return nil
	}
	return err
}
