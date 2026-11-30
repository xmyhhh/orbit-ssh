package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/pkg/sftp"
)

const mcpFileTransferLimit = 100 * 1024 * 1024

// mcpTransferRoot returns the sandbox directory configured for local MCP file
// transfers. Both directions require the explicit transfer permission; a
// download may write local files and an upload may read them.
func (a *App) mcpTransferRoot() (string, error) {
	if err := a.allowMCPFiles(); err != nil {
		return "", err
	}
	preferences := a.store.snapshot().Preferences
	if !preferences.MCPAllowFileTransfer {
		return "", errors.New("请先在偏好设置中启用“允许 AI 传输文件”")
	}
	root := strings.TrimSpace(preferences.MCPFileTransferDir)
	if root == "" {
		return "", errors.New("请先在偏好设置中选择 MCP 文件传输目录")
	}
	if !filepath.IsAbs(root) {
		return "", errors.New("MCP 文件传输目录必须是绝对路径")
	}
	return filepath.Clean(root), nil
}

func (a *App) mcpUploadFile(ctx context.Context, sessionID, localPath, remotePath string, overwrite bool) (map[string]any, error) {
	if sessionID == "" {
		return nil, errors.New("session_id 不能为空")
	}
	root, err := a.mcpTransferRoot()
	if err != nil {
		return nil, err
	}
	localPath, err = mcpLocalTransferPath(root, localPath, true)
	if err != nil {
		return nil, err
	}
	localInfo, err := os.Stat(localPath)
	if err != nil {
		return nil, err
	}
	if localInfo.Size() > mcpFileTransferLimit {
		return nil, fmt.Errorf("本机文件超过 %d MB，MCP 单文件传输上限为 %d MB", mcpFileTransferLimit/1024/1024, mcpFileTransferLimit/1024/1024)
	}
	remotePath, err = mcpRemoteTransferPath(remotePath)
	if err != nil {
		return nil, err
	}
	client, err := a.sftpClient(sessionID)
	if err != nil {
		return nil, err
	}
	_, exists, err := mcpRemoteFile(client, remotePath, false)
	if err != nil {
		return nil, err
	}
	if !exists {
		parent, statErr := client.Stat(path.Dir(remotePath))
		if statErr != nil {
			return nil, fmt.Errorf("远程目标目录不可用：%w", statErr)
		}
		if !parent.IsDir() {
			return nil, errors.New("远程目标目录不是文件夹")
		}
	}
	if exists && !overwrite {
		return nil, errors.New("远程目标已存在；如需覆盖请输入 overwrite=true")
	}
	if exists {
		if err := a.confirmMCPTransferOverwrite("覆盖远程文件？", remotePath+" 已存在，是否允许 AI 覆盖？"); err != nil {
			return nil, err
		}
	}
	if err := uploadAtomic(ctx, client, localPath, remotePath, func(int64, int64) {}); err != nil {
		return nil, err
	}
	digest, err := fileSHA256(localPath)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"direction": "upload", "sessionId": sessionID, "localPath": localPath,
		"remotePath": remotePath, "bytes": localInfo.Size(), "sha256": digest,
		"overwritten": exists,
	}, nil
}

func (a *App) mcpDownloadFile(ctx context.Context, sessionID, remotePath, localPath string, overwrite bool) (map[string]any, error) {
	if sessionID == "" {
		return nil, errors.New("session_id 不能为空")
	}
	root, err := a.mcpTransferRoot()
	if err != nil {
		return nil, err
	}
	remotePath, err = mcpRemoteTransferPath(remotePath)
	if err != nil {
		return nil, err
	}
	client, err := a.sftpClient(sessionID)
	if err != nil {
		return nil, err
	}
	remoteInfo, exists, err := mcpRemoteFile(client, remotePath, true)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, errors.New("远程文件不存在")
	}
	if remoteInfo.Size() > mcpFileTransferLimit {
		return nil, fmt.Errorf("远程文件超过 %d MB，MCP 单文件传输上限为 %d MB", mcpFileTransferLimit/1024/1024, mcpFileTransferLimit/1024/1024)
	}
	localPath, err = mcpLocalTransferPath(root, localPath, false)
	if err != nil {
		return nil, err
	}
	_, statErr := os.Lstat(localPath)
	existing := statErr == nil
	if statErr != nil && !os.IsNotExist(statErr) {
		return nil, statErr
	}
	if existing && !overwrite {
		return nil, errors.New("本机目标已存在；如需覆盖请输入 overwrite=true")
	}
	if existing {
		if err := a.confirmMCPTransferOverwrite("覆盖本机文件？", localPath+" 已存在，是否允许 AI 覆盖？"); err != nil {
			return nil, err
		}
	}
	if err := downloadAtomic(ctx, client, remotePath, localPath, func(int64, int64) {}); err != nil {
		return nil, err
	}
	digest, err := fileSHA256(localPath)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"direction": "download", "sessionId": sessionID, "remotePath": remotePath,
		"localPath": localPath, "bytes": remoteInfo.Size(), "sha256": digest,
		"overwritten": existing,
	}, nil
}

func (a *App) confirmMCPTransferOverwrite(title, message string) error {
	if a.ctx == nil {
		return errors.New("请先打开 Orbit SSH 应用界面")
	}
	// Make the confirmation visible when the window is hidden to the tray.
	a.showFromTray()
	confirmed, err := confirmAction(a.ctx, title, message, "覆盖")
	if err != nil {
		return err
	}
	if !confirmed {
		return errors.New("用户拒绝了覆盖文件")
	}
	return nil
}

func mcpRemoteTransferPath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("remote_path 不能为空")
	}
	if strings.ContainsRune(raw, '\x00') {
		return "", errors.New("remote_path 包含无效字符")
	}
	if !remoteAbsolute(raw) {
		return "", errors.New("remote_path 请使用绝对路径")
	}
	return path.Clean(raw), nil
}

func mcpRemoteFile(client *sftp.Client, remote string, mustExist bool) (os.FileInfo, bool, error) {
	info, err := client.Lstat(remote)
	if os.IsNotExist(err) {
		if mustExist {
			return nil, false, errors.New("远程文件不存在")
		}
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, false, errors.New("不支持远程符号链接")
	}
	if info.IsDir() {
		return nil, false, errors.New("请指定远程文件而不是目录")
	}
	if !info.Mode().IsRegular() {
		return nil, false, errors.New("远程路径不是普通文件")
	}
	return info, true, nil
}

// mcpLocalTransferPath confines a local transfer path to the configured
// directory. It resolves symlinked parent directories before comparing paths,
// so a link inside the sandbox cannot escape it. The final path component must
// never be a symlink, directory, or special file.
func mcpLocalTransferPath(root, raw string, mustExist bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("local_path 不能为空")
	}
	if !filepath.IsAbs(raw) {
		return "", errors.New("local_path 请使用绝对路径")
	}
	raw = filepath.Clean(raw)
	root = filepath.Clean(root)
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("MCP 文件传输目录不可用：%w", err)
	}
	rootInfo, err := os.Stat(rootReal)
	if err != nil {
		return "", fmt.Errorf("MCP 文件传输目录不可用：%w", err)
	}
	if !rootInfo.IsDir() {
		return "", errors.New("MCP 文件传输目录不是文件夹")
	}
	info, statErr := os.Lstat(raw)
	exists := statErr == nil
	if statErr != nil && !os.IsNotExist(statErr) {
		return "", statErr
	}
	if exists && info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("不支持本机符号链接")
	}
	var resolved string
	if exists {
		resolved, err = filepath.EvalSymlinks(raw)
		if err != nil {
			return "", err
		}
	} else {
		if mustExist {
			return "", fmt.Errorf("本机文件不存在：%s", raw)
		}
		parentReal, parentErr := filepath.EvalSymlinks(filepath.Dir(raw))
		if parentErr != nil {
			return "", fmt.Errorf("本机目标目录不可用：%w", parentErr)
		}
		parentInfo, parentErr := os.Stat(parentReal)
		if parentErr != nil {
			return "", fmt.Errorf("本机目标目录不可用：%w", parentErr)
		}
		if !parentInfo.IsDir() {
			return "", errors.New("本机目标目录不是文件夹")
		}
		resolved = filepath.Join(parentReal, filepath.Base(raw))
	}
	rel, relErr := filepath.Rel(rootReal, resolved)
	if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("本机路径必须位于 MCP 文件传输目录内：%s", rootReal)
	}
	if exists {
		if info.IsDir() {
			return "", errors.New("请指定本机文件而不是目录")
		}
		if !info.Mode().IsRegular() {
			return "", errors.New("本机路径不是普通文件")
		}
	}
	return resolved, nil
}

func fileSHA256(filename string) (string, error) {
	file, err := os.Open(filename)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err = io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
