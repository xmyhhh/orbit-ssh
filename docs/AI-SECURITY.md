# AI 与凭据安全

Orbit SSH 的凭据保护目标是：**降低误用和误泄露，不把应用内加密当成同一系统用户下的安全边界。**

## 先明确威胁模型

Orbit SSH 默认把密码和私钥口令交给系统凭据库：Windows 凭据管理器、macOS 钥匙串、Linux Secret Service、Android Keystore；也可以启用主密码加密保管库，把凭据加密保存在本机文件。它能防止：

- 其他系统用户读取；
- 磁盘或备份被单独拿走后的离线读取；
- 密码被写进 `workspace.json`、导出文件、日志或 MCP 返回值。

它不能防止：

- 以**同一个系统用户**运行的程序（包括 AI 代理、脚本、恶意软件）调用系统凭据接口读取密码；启用保管库后，解锁状态下仍可读取进程内存或键盘输入；
- 同一用户读取 Orbit SSH 进程内存、剪贴板、`.ssh`、终端历史和 MCP 令牌；
- AI 通过 MCP 或界面自动化让 Orbit SSH 代替它使用凭据；
- 键盘记录、屏幕读取和提示注入。

批准 AI 的解锁请求和手动解锁都会启动同一个 24 小时自动锁定计时，这会扩大同一用户进程读取内存的窗口；不需要时请点击「立即锁定」。

因此，“加密保存，只有 Orbit SSH 能读”在密码学上成立，在操作系统层面不成立。加密保管库提高的是离线读取和误用的门槛，不是同用户隔离边界。

## 推荐架构：AI 用自己的身份

最有效的一步不是把密码藏得更深，而是让 AI 的环境里没有你的密码。

### 1. 给 AI 独立的系统用户或虚拟机

- **独立 Windows 标准用户**：AI 读不到你的 DPAPI/凭据管理器、`%APPDATA%\OrbitSSH`、`.ssh` 和 OpenCode 数据目录。
- **独立虚拟机**：AI 可以在 VM 内拥有管理员权限，但碰不到宿主机凭据；不要共享剪贴板、文件夹或磁盘。
- **不要用 WSL 当隔离边界**：WSL 仍以你的 Windows 用户身份运行，`/mnt/c` 可以读到你的用户目录。

### 2. 给 AI 自己的 SSH key 和低权限账号

```bash
# 服务器上创建低权限账号
useradd -m -s /bin/bash ai
install -d -m 700 -o ai -g ai /home/ai/.ssh
# 将 AI 用户下的公钥写入 /home/ai/.ssh/authorized_keys
chown ai:ai /home/ai/.ssh/authorized_keys
chmod 600 /home/ai/.ssh/authorized_keys
```

只授予必要的 sudo 命令，不要使用 `ai ALL=(ALL) NOPASSWD: ALL`。需要交互式终端时不要直接用 `restrict`，按需逐项关闭转发能力。

### 3. 服务器关闭密码登录

```bash
sed -i 's/^#\?PasswordAuthentication.*/PasswordAuthentication no/' /etc/ssh/sshd_config
sed -i 's/^#\?PermitRootLogin.*/PermitRootLogin prohibit-password/' /etc/ssh/sshd_config
sshd -t && systemctl reload ssh
sshd -T | grep -Ei 'passwordauthentication|permitrootlogin'
```

注意 `/etc/ssh/sshd_config.d/*.conf` 可能覆盖主配置，最终以 `sshd -T` 为准。

### 4. 主用户保留 break-glass 凭据

root 密码只放在硬件密钥、密码管理器或云厂商控制台，不保存到 AI 可访问的环境。日常登录优先使用密钥、SSH Agent 或短时证书。

## Orbit SSH 内的设置

1. **不要默认保存密码**：连接对话框的「记住密码」默认关闭。确实需要保存时，确认你接受“同一系统用户下的程序可以读取它”。
2. **启用加密保管库**：偏好设置 → 安全 → 启用，设置主密码。启用后旧凭据会迁移并从系统凭据库删除；锁定时 AI 不能使用已保存凭据，也不能自行解锁，只能调用 `request_vault_unlock` 请求你在界面中输入主密码。所有解锁（手动或 AI 请求）都使用同一个闲置 24 小时自动锁定计时器，期间使用已保存凭据会重新计时；离开电脑前仍可手动锁定。当前不监听系统锁屏/睡眠事件。
3. **关闭不需要的 AI 权限**：偏好设置 → 集成 → AI 连接，只开启真正需要的连接、输入、文件和传输权限。
4. **保持「允许 AI 使用已保存密码」关闭**：AI 的 `connect_host` 必须显式传入本次密码，或改用密钥/Agent。
5. **对密码主机关闭 AI 访问**：主机设置 → AI 访问。关闭后，该主机的会话、终端、文件、监控和历史都不会暴露给 AI。
6. **查看「安全」页的使用记录（桌面端）**：每次使用已保存密码或私钥口令都会记录来源（手动/AI）和时间；AI 被拒绝使用已保存密码时也会记录。
7. **不要给 AI 转发 MCP 令牌**：令牌文件与你的用户权限相同，AI 能读到时就可以直接调用 MCP。

## Orbit SSH 做了什么

- 密码和私钥口令只写入系统凭据库或加密保管库，不写入 `workspace.json`；
- 可选主密码保管库使用 Argon2id 派生密钥和 AES-256-GCM，主密码不落盘，所有解锁统一在闲置 24 小时后自动锁定；AI 请求解锁同样使用该计时器；
- 主机导出、`list_hosts`、MCP 事件和错误信息不包含密码；
- AI 连接默认不能回退到已保存密码或已保存私钥口令；保管库锁定时 AI 不能自行解锁，只能请求用户输入主密码，批准后与其他解锁一样在闲置 24 小时后自动锁定；
- `read_terminal`、`run_command` 的等待输出、`get_metrics` 的进程命令行和 `search_terminal_history` 会脱敏常见密码、令牌、私钥块和密码哈希；
- 「安全」页记录已保存凭据的使用和 AI 被拒绝的尝试；
- 主机指纹首次连接必须核对，变化时拒绝连接。

这些措施用于防“AI 顺手复用/读到密码”，不是防“同一用户下的恶意进程”。真正的隔离仍然是独立系统用户、虚拟机、硬件密钥或远程 PAM/短时证书。

## 如果密码可能已经泄露

1. 立即在服务器上更换密码，并检查 `~/.ssh/authorized_keys`、`/etc/ssh/sshd_config`、`/etc/passwd`、sudoers、cron、systemd 服务和启动脚本。
2. 吊销不再使用的 SSH key，重新生成并只部署公钥。
3. 如果服务器可能已被控制，先重装或从可信快照恢复，再部署新凭据；不要在仍被控制的机器上更换密码。
4. 检查云厂商控制台、邮件和账号的登录记录，确认没有新增 API key、快照、防火墙规则或后门账号。
5. 清理 Orbit SSH 中不再需要的已保存密码，并检查「安全」页是否有异常的 AI 使用记录。
