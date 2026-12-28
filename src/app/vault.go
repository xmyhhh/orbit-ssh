package app

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"

	"orbitssh/src/platform"
)

const (
	vaultVersion            = 1
	vaultKDF                = "argon2id"
	vaultKDFTime     uint32 = 3
	vaultKDFMemory   uint32 = 64 * 1024
	vaultKDFThreads  uint8  = 4
	vaultKeyBytes           = 32
	vaultSaltBytes          = 16
	vaultMinPassword        = 10
	// Every unlock uses one auto-lock timer. It is deliberately long: the
	// vault is meant to stay out of the way during a working day, and the user
	// can always lock it immediately from Preferences.
	defaultVaultIdle = 24 * time.Hour
)

var (
	errVaultLocked        = errors.New("VAULT_LOCKED|凭据保管库已锁定，请在偏好设置 → 安全中解锁，或由 AI 调用 request_vault_unlock 请求你解锁")
	errVaultNotConfigured = errors.New("凭据保管库尚未启用")
)

// VaultStatus is safe to expose to the WebView: it contains no key material.
type VaultStatus struct {
	Configured    bool `json:"configured"`
	Unlocked      bool `json:"unlocked"`
	AutoLockHours int  `json:"autoLockHours"`
	// LockedAfter is the next auto-lock time while the vault is unlocked. It
	// moves forward whenever a saved credential is used.
	LockedAfter int64 `json:"lockedAfter,omitempty"`
}

type VaultSetupResult struct {
	Migrated int    `json:"migrated"`
	Warning  string `json:"warning"`
}

type VaultCleanupResult struct {
	Removed int    `json:"removed"`
	Warning string `json:"warning"`
}

type vaultFile struct {
	Version    int    `json:"version"`
	KDF        string `json:"kdf"`
	Salt       string `json:"salt"`
	Time       uint32 `json:"time"`
	Memory     uint32 `json:"memory"`
	Threads    uint8  `json:"threads"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
	UpdatedAt  int64  `json:"updatedAt"`
}

// GetVaultStatus reports whether the encrypted vault exists and whether its
// key is currently in memory. It never unlocks the vault.
func (a *App) GetVaultStatus() VaultStatus {
	a.vaultMu.Lock()
	defer a.vaultMu.Unlock()
	hours := 0
	if a.vaultIdleTimeout > 0 {
		hours = int(a.vaultIdleTimeout / time.Hour)
	}
	lockedAfter := int64(0)
	if a.vaultKey != nil && a.vaultIdleTimeout > 0 && !a.vaultLastUsed.IsZero() {
		lockedAfter = a.vaultLastUsed.Add(a.vaultIdleTimeout).UnixMilli()
	}
	return VaultStatus{
		Configured: a.vaultConfigured, Unlocked: a.vaultKey != nil,
		AutoLockHours: hours, LockedAfter: lockedAfter,
	}
}

// SetupVault creates the encrypted vault and migrates credentials that are
// currently in the OS keyring for saved hosts. Old keyring entries are deleted
// only after the encrypted file has been written successfully.
func (a *App) SetupVault(password string) (VaultSetupResult, error) {
	if err := a.ready(); err != nil {
		return VaultSetupResult{}, err
	}
	if utf8.RuneCountInString(password) < vaultMinPassword {
		return VaultSetupResult{}, fmt.Errorf("主密码至少需要 %d 个字符", vaultMinPassword)
	}
	a.vaultMu.Lock()
	defer a.vaultMu.Unlock()
	if a.vaultConfigured {
		return VaultSetupResult{}, errors.New("凭据保管库已经启用")
	}
	if a.vaultPath == "" {
		return VaultSetupResult{}, errors.New("配置目录尚未初始化")
	}

	data := map[string]string{}
	var warnings []string
	type migration struct {
		remove func() error
	}
	var migrations []migration
	for _, host := range a.store.snapshot().Hosts {
		id := host.ID
		if value, err := platform.GetLoginPassword(id); err == nil && value != "" {
			data["password:"+id] = value
			migrations = append(migrations, migration{remove: func() error { return platform.DeleteLoginPassword(id) }})
		} else if err != nil && !errors.Is(err, platform.ErrCredentialNotFound) {
			warnings = append(warnings, fmt.Sprintf("无法读取 %s 的已保存密码：%v", host.Name, err))
		}
		if value, err := platform.GetKeyPassphrase(id); err == nil && value != "" {
			data["key:"+id] = value
			migrations = append(migrations, migration{remove: func() error { return platform.DeleteKeyPassphrase(id) }})
		} else if err != nil && !errors.Is(err, platform.ErrCredentialNotFound) {
			warnings = append(warnings, fmt.Sprintf("无法读取 %s 的私钥口令：%v", host.Name, err))
		}
	}

	file, key, salt, err := sealVault(data, password)
	if err != nil {
		return VaultSetupResult{}, err
	}
	if err = writeVaultFile(a.vaultPath, file); err != nil {
		zeroBytes(key)
		return VaultSetupResult{}, fmt.Errorf("保存保管库失败：%w", err)
	}
	a.vaultConfigured = true
	a.vaultKey = key
	a.vaultSalt = salt
	a.vaultKDFTime = file.Time
	a.vaultKDFMemory = file.Memory
	a.vaultKDFThreads = file.Threads
	a.vaultData = data
	a.touchVaultLocked()

	for _, migration := range migrations {
		if err := migration.remove(); err != nil && !errors.Is(err, platform.ErrCredentialNotFound) {
			warnings = append(warnings, fmt.Sprintf("未能从系统凭据库删除旧凭据：%v", err))
		}
	}
	return VaultSetupResult{Migrated: len(data), Warning: strings.Join(warnings, "；")}, nil
}

// CleanupLegacyCredentials removes keyring entries for saved hosts after the
// vault is enabled. It is a safety net for a failed migration or a crash
// between writing the vault and deleting the old entries.
func (a *App) CleanupLegacyCredentials() (VaultCleanupResult, error) {
	if err := a.ready(); err != nil {
		return VaultCleanupResult{}, err
	}
	a.vaultMu.Lock()
	configured, unlocked := a.vaultConfigured, a.vaultKey != nil
	a.vaultMu.Unlock()
	if !configured {
		return VaultCleanupResult{}, errVaultNotConfigured
	}
	if !unlocked {
		return VaultCleanupResult{}, errVaultLocked
	}
	removed := 0
	var warnings []string
	for _, host := range a.store.snapshot().Hosts {
		if err := platform.DeleteLoginPassword(host.ID); err == nil {
			removed++
		} else if !errors.Is(err, platform.ErrCredentialNotFound) {
			warnings = append(warnings, fmt.Sprintf("无法删除 %s 的旧密码：%v", host.Name, err))
		}
		if err := platform.DeleteKeyPassphrase(host.ID); err == nil {
			removed++
		} else if !errors.Is(err, platform.ErrCredentialNotFound) {
			warnings = append(warnings, fmt.Sprintf("无法删除 %s 的旧私钥口令：%v", host.Name, err))
		}
	}
	return VaultCleanupResult{Removed: removed, Warning: strings.Join(warnings, "；")}, nil
}

// UnlockVault derives the key from the master password and keeps it in memory
// until LockVault or the shared auto-lock timer runs.
func (a *App) UnlockVault(password string) error {
	a.vaultMu.Lock()
	if !a.vaultConfigured {
		a.vaultMu.Unlock()
		return errVaultNotConfigured
	}
	if a.vaultKey != nil {
		a.vaultMu.Unlock()
		return nil
	}
	file, err := readVaultFile(a.vaultPath)
	if err != nil {
		a.vaultMu.Unlock()
		return err
	}
	data, key, salt, err := openVault(file, password)
	if err != nil {
		a.vaultMu.Unlock()
		return err
	}
	a.vaultKey = key
	a.vaultSalt = salt
	a.vaultKDFTime = file.Time
	a.vaultKDFMemory = file.Memory
	a.vaultKDFThreads = file.Threads
	a.vaultData = data
	a.touchVaultLocked()
	a.vaultMu.Unlock()
	if a.emit != nil {
		a.emit("vault:unlocked")
	}
	return nil
}

// LockVault drops the derived key and decrypted credentials from memory.
func (a *App) LockVault() error {
	a.lockVault()
	return nil
}

func (a *App) lockVault() {
	a.vaultMu.Lock()
	locked := a.vaultKey != nil
	a.clearVaultKeyLocked()
	a.vaultMu.Unlock()
	if locked && a.emit != nil {
		a.emit("vault:locked")
	}
}

// ChangeVaultPassword verifies the old password and re-encrypts the same data
// with a new salt and key.
func (a *App) ChangeVaultPassword(oldPassword, newPassword string) error {
	if utf8.RuneCountInString(newPassword) < vaultMinPassword {
		return fmt.Errorf("主密码至少需要 %d 个字符", vaultMinPassword)
	}
	a.vaultMu.Lock()
	defer a.vaultMu.Unlock()
	if !a.vaultConfigured {
		return errVaultNotConfigured
	}
	file, err := readVaultFile(a.vaultPath)
	if err != nil {
		return err
	}
	data, _, _, err := openVault(file, oldPassword)
	if err != nil {
		return err
	}
	next, key, salt, err := sealVault(data, newPassword)
	if err != nil {
		return err
	}
	if err = writeVaultFile(a.vaultPath, next); err != nil {
		zeroBytes(key)
		return fmt.Errorf("保存新主密码失败：%w", err)
	}
	zeroBytes(a.vaultKey)
	a.vaultKey = key
	a.vaultSalt = salt
	a.vaultKDFTime = next.Time
	a.vaultKDFMemory = next.Memory
	a.vaultKDFThreads = next.Threads
	a.vaultData = data
	a.touchVaultLocked()
	return nil
}

func (a *App) clearVaultKeyLocked() {
	zeroBytes(a.vaultKey)
	a.vaultKey = nil
	a.vaultData = nil
	a.vaultSalt = nil
	if a.vaultTimer != nil {
		a.vaultTimer.Stop()
		a.vaultTimer = nil
	}
}

func (a *App) touchVaultLocked() {
	a.vaultLastUsed = time.Now()
	if a.vaultTimer != nil {
		a.vaultTimer.Stop()
		a.vaultTimer = nil
	}
	if a.vaultIdleTimeout <= 0 {
		return
	}
	a.vaultTimer = time.AfterFunc(a.vaultIdleTimeout, a.autoLockVault)
}

func (a *App) autoLockVault() {
	a.vaultMu.Lock()
	if a.vaultKey == nil {
		a.vaultMu.Unlock()
		return
	}
	if a.vaultIdleTimeout > 0 {
		if remaining := a.vaultIdleTimeout - time.Since(a.vaultLastUsed); remaining > 0 {
			a.vaultTimer = time.AfterFunc(remaining, a.autoLockVault)
			a.vaultMu.Unlock()
			return
		}
	}
	a.clearVaultKeyLocked()
	a.vaultMu.Unlock()
	if a.emit != nil {
		a.emit("vault:locked")
	}
}

// Credential access falls back to the OS keyring until a vault is configured.
// Once configured, the keyring is never used again, so old entries cannot be
// read by another process running as the same user.
func (a *App) getLoginPassword(id string) (string, error) {
	a.vaultMu.Lock()
	if a.vaultConfigured {
		defer a.vaultMu.Unlock()
		return a.vaultGetLocked("password:" + id)
	}
	a.vaultMu.Unlock()
	return platform.GetLoginPassword(id)
}

func (a *App) setLoginPassword(id, value string) error {
	a.vaultMu.Lock()
	if a.vaultConfigured {
		defer a.vaultMu.Unlock()
		return a.vaultSetLocked("password:"+id, value)
	}
	a.vaultMu.Unlock()
	return platform.SetLoginPassword(id, value)
}

func (a *App) deleteLoginPassword(id string) error {
	a.vaultMu.Lock()
	if a.vaultConfigured {
		defer a.vaultMu.Unlock()
		return a.vaultDeleteLocked("password:" + id)
	}
	a.vaultMu.Unlock()
	return platform.DeleteLoginPassword(id)
}

func (a *App) getKeyPassphrase(id string) (string, error) {
	a.vaultMu.Lock()
	if a.vaultConfigured {
		defer a.vaultMu.Unlock()
		return a.vaultGetLocked("key:" + id)
	}
	a.vaultMu.Unlock()
	return platform.GetKeyPassphrase(id)
}

func (a *App) setKeyPassphrase(id, value string) error {
	a.vaultMu.Lock()
	if a.vaultConfigured {
		defer a.vaultMu.Unlock()
		return a.vaultSetLocked("key:"+id, value)
	}
	a.vaultMu.Unlock()
	return platform.SetKeyPassphrase(id, value)
}

func (a *App) deleteKeyPassphrase(id string) error {
	a.vaultMu.Lock()
	if a.vaultConfigured {
		defer a.vaultMu.Unlock()
		return a.vaultDeleteLocked("key:" + id)
	}
	a.vaultMu.Unlock()
	return platform.DeleteKeyPassphrase(id)
}

func (a *App) vaultGetLocked(key string) (string, error) {
	if a.vaultKey == nil {
		return "", errVaultLocked
	}
	a.touchVaultLocked()
	value, ok := a.vaultData[key]
	if !ok {
		return "", platform.ErrCredentialNotFound
	}
	return value, nil
}

func (a *App) vaultSetLocked(key, value string) error {
	if a.vaultKey == nil {
		return errVaultLocked
	}
	if a.vaultData == nil {
		a.vaultData = map[string]string{}
	}
	previous, existed := a.vaultData[key]
	a.vaultData[key] = value
	if err := a.persistVaultLocked(); err != nil {
		if existed {
			a.vaultData[key] = previous
		} else {
			delete(a.vaultData, key)
		}
		return err
	}
	a.touchVaultLocked()
	return nil
}

func (a *App) vaultDeleteLocked(key string) error {
	if a.vaultKey == nil {
		return errVaultLocked
	}
	previous, existed := a.vaultData[key]
	if !existed {
		return nil
	}
	delete(a.vaultData, key)
	if err := a.persistVaultLocked(); err != nil {
		a.vaultData[key] = previous
		return err
	}
	a.touchVaultLocked()
	return nil
}

func (a *App) persistVaultLocked() error {
	if a.vaultKey == nil {
		return errVaultLocked
	}
	if len(a.vaultSalt) == 0 {
		return errors.New("保管库密钥状态异常，请重新解锁")
	}
	nonce, ciphertext, err := encryptVaultData(a.vaultData, a.vaultKey)
	if err != nil {
		return err
	}
	file := vaultFile{
		Version: vaultVersion, KDF: vaultKDF,
		Salt: base64.StdEncoding.EncodeToString(a.vaultSalt),
		Time: a.vaultKDFTime, Memory: a.vaultKDFMemory, Threads: a.vaultKDFThreads,
		Nonce: base64.StdEncoding.EncodeToString(nonce), Ciphertext: base64.StdEncoding.EncodeToString(ciphertext),
		UpdatedAt: time.Now().UnixMilli(),
	}
	return writeVaultFile(a.vaultPath, file)
}

func sealVault(data map[string]string, password string) (vaultFile, []byte, []byte, error) {
	salt := make([]byte, vaultSaltBytes)
	if _, err := rand.Read(salt); err != nil {
		return vaultFile{}, nil, nil, err
	}
	key := argon2.IDKey([]byte(password), salt, vaultKDFTime, vaultKDFMemory, vaultKDFThreads, vaultKeyBytes)
	nonce, ciphertext, err := encryptVaultData(data, key)
	if err != nil {
		zeroBytes(key)
		return vaultFile{}, nil, nil, err
	}
	file := vaultFile{
		Version: vaultVersion, KDF: vaultKDF,
		Salt: base64.StdEncoding.EncodeToString(salt),
		Time: vaultKDFTime, Memory: vaultKDFMemory, Threads: vaultKDFThreads,
		Nonce: base64.StdEncoding.EncodeToString(nonce), Ciphertext: base64.StdEncoding.EncodeToString(ciphertext),
		UpdatedAt: time.Now().UnixMilli(),
	}
	return file, key, salt, nil
}

func openVault(file vaultFile, password string) (map[string]string, []byte, []byte, error) {
	if file.Version != vaultVersion || file.KDF != vaultKDF {
		return nil, nil, nil, errors.New("保管库格式不受支持，请升级 Orbit SSH")
	}
	if file.Time == 0 || file.Time > 10 || file.Memory < 8*1024 || file.Memory > 256*1024 || file.Threads == 0 || file.Threads > 16 {
		return nil, nil, nil, errors.New("保管库参数异常，文件可能已损坏")
	}
	salt, err := base64.StdEncoding.DecodeString(file.Salt)
	if err != nil || len(salt) < 8 {
		return nil, nil, nil, errors.New("保管库盐值无效，文件可能已损坏")
	}
	nonce, err := base64.StdEncoding.DecodeString(file.Nonce)
	if err != nil {
		return nil, nil, nil, errors.New("保管库随机数无效，文件可能已损坏")
	}
	ciphertext, err := base64.StdEncoding.DecodeString(file.Ciphertext)
	if err != nil {
		return nil, nil, nil, errors.New("保管库密文无效，文件可能已损坏")
	}
	key := argon2.IDKey([]byte(password), salt, file.Time, file.Memory, file.Threads, vaultKeyBytes)
	block, err := aes.NewCipher(key)
	if err != nil {
		zeroBytes(key)
		return nil, nil, nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		zeroBytes(key)
		return nil, nil, nil, err
	}
	if len(nonce) != gcm.NonceSize() {
		zeroBytes(key)
		return nil, nil, nil, errors.New("保管库随机数长度无效，文件可能已损坏")
	}
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		zeroBytes(key)
		return nil, nil, nil, errors.New("VAULT_BAD_PASSWORD|主密码错误，或保管库文件已损坏")
	}
	var data map[string]string
	if err = json.Unmarshal(plaintext, &data); err != nil {
		zeroBytes(key)
		return nil, nil, nil, errors.New("保管库内容无法读取，文件可能已损坏")
	}
	zeroBytes(plaintext)
	if data == nil {
		data = map[string]string{}
	}
	return data, key, salt, nil
}

func encryptVaultData(data map[string]string, key []byte) ([]byte, []byte, error) {
	plaintext, err := json.Marshal(data)
	if err != nil {
		return nil, nil, err
	}
	defer zeroBytes(plaintext)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return nil, nil, err
	}
	return nonce, gcm.Seal(nil, nonce, plaintext, nil), nil
}

func readVaultFile(path string) (vaultFile, error) {
	if path == "" {
		return vaultFile{}, errVaultNotConfigured
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return vaultFile{}, errors.New("保管库文件不存在，请重新启用保管库")
	}
	if err != nil {
		return vaultFile{}, err
	}
	var file vaultFile
	if err = json.Unmarshal(data, &file); err != nil {
		return vaultFile{}, errors.New("保管库文件无法读取，文件可能已损坏")
	}
	return file, nil
}

func writeVaultFile(path string, file vaultFile) error {
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	directory := filepath.Dir(path)
	if err = os.MkdirAll(directory, 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(directory, ".credential-vault-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if err = temp.Chmod(0600); err == nil {
		_, err = temp.Write(data)
	}
	if err == nil {
		err = temp.Sync()
	}
	closeErr := temp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(temp.Name(), path)
}

func zeroBytes(value []byte) {
	for index := range value {
		value[index] = 0
	}
}
