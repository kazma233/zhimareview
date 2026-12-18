# Runbook：ssh_e2e_server 端到端测试

用 WSL 发行版 `ssh_e2e_server` 里真实 OpenSSH 的 sshd 验证 `fsx.SSH`
传输层（`internal/fsx/sshe2e_test.go`，环境变量门控）。与进程内夹具
（`sshtest_test.go`）的分工：夹具覆盖选择器/管线逻辑，E2E 覆盖真实
OpenSSH 的算法协商、host key 校验链与 sftp-server 子系统行为。

## 拓扑与凭据

- WSL 发行版：`ssh_e2e_server`（Ubuntu，systemd 已启用，默认用户 `tester`）
- sshd：daemon 模式（socket 激活已禁用），监听 2222（22 同时开着，无害）
- 凭据：`tester` / `e2etestpw`（**仅本容器测试用**，非真实凭据）；另有
  Windows 侧生成的 ed25519 测试密钥（放临时目录，不进仓库）
- WSL2 localhost 转发：Windows 直连 `127.0.0.1:2222`

## 一次性配置（root 运行）

```bash
wsl -d ssh_e2e_server -u root -e bash -lc '
set -e
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq && apt-get install -y -qq openssh-server
mkdir -p /run/sshd
echo "tester:e2etestpw" | chpasswd
systemctl disable --now ssh.socket || true
printf "Port 2222\nPasswordAuthentication yes\nPubkeyAuthentication yes\n" \
  > /etc/ssh/sshd_config.d/e2e.conf
systemctl enable ssh.service
systemctl restart ssh
echo -n "e2e-ok" > /home/tester/e2e-probe.txt
chown tester:tester /home/tester/e2e-probe.txt
install -d -m 700 -o tester -g tester /home/tester/.ssh
grep -v zhima-e2e /home/tester/.ssh/authorized_keys > /home/tester/.ssh/authorized_keys.new 2>/dev/null || true
echo <测试公钥一行> >> /home/tester/.ssh/authorized_keys.new
mv /home/tester/.ssh/authorized_keys.new /home/tester/.ssh/authorized_keys
chown tester:tester /home/tester/.ssh/authorized_keys
chmod 600 /home/tester/.ssh/authorized_keys
'
```

测试密钥生成（Windows 侧，临时目录；公钥行填进上面的 authorized_keys）：

```
ssh-keygen -t ed25519 -N '""' -C zhima-e2e -f <临时目录>\e2e_key
```

## 运行 E2E

**先唤醒发行版**（WSL VM 空闲约 15 秒自动关机，systemd 也不豁免；
`wsl -e` 任一命令即唤醒，sshd 由 systemd 开机自启）：

```
wsl -d ssh_e2e_server -e bash -lc "true"
```

随即（PowerShell）设置环境并跑测试：

```powershell
$env:ZHIMA_SSH_E2E_ADDR='127.0.0.1:2222'
$env:ZHIMA_SSH_E2E_USER='tester'
$env:ZHIMA_SSH_E2E_PASSWORD='e2etestpw'
$env:ZHIMA_SSH_E2E_KEY='<临时目录>\e2e_key'
$env:ZHIMA_SSH_E2E_KNOWNHOSTS='<临时目录>\known_hosts'
$env:ZHIMA_SSH_E2E_PROBE='/home/tester/e2e-probe.txt'
$env:ZHIMA_SSH_E2E_HOME='/home/tester'
go test -count=1 -timeout 120s -v -run "TestE2E" ./internal/fsx/
```

四个用例：`TestE2EPasswordAuth`（密码 + known_hosts 校验 + SFTP 读写）、
`TestE2EKeyAuth`（默认密钥发现路径 + 公钥认证）、
`TestE2EUnknownHostFingerprint`（真实服务器公钥指纹 = 模态展示值）、
`TestE2EWrongPassword`（认证失败可区分于不可达）。
不设环境变量时整体 SKIP，不影响常规 `go test ./...`。

## git 仓库布点（切片 3/4 E2E）

E2E 还覆盖远程 git（发现/status/历史/还原写回/应用层全链路），需要
服务端装 git 并布好测试仓库：

```bash
wsl -d ssh_e2e_server -u root -e bash -lc 'apt-get install -y -qq git'
wsl -d ssh_e2e_server -e bash -lc '
rm -rf /home/tester/e2e-root
mkdir -p /home/tester/e2e-root/proj/src /home/tester/e2e-root/proj/vendor/lib/.git /home/tester/e2e-root/proj/nested
cd /home/tester/e2e-root/proj
git init -q -b main
git config user.name t
git config user.email t@t
echo one > src/main.go
echo base > README.md
git add -A
git commit -qm init
echo modified >> README.md
cd nested
git init -q -b main
echo x > f.txt
git add -A
git -c user.name=t -c user.email=t@t commit -qm nested-init
'
```

布局语义（被 E2E 断言）：`proj` 是根下唯一登记仓库；`proj/nested` 是
嵌套仓库（非根仓库祖先 → 不登记）；`vendor/lib/.git` 假仓库（vendor
剪枝 → 不发现）；`README.md` 留一处未暂存修改。用例：

- `TestE2ERemoteGitDiscovery` / `TestE2ERemoteGitStatus` /
  `TestE2ERemoteGitRestore` / `TestE2ERemoteGitHistory` /
  `TestE2ERemoteGitWorktreeRead`（internal/git，环境同上，另设
  `ZHIMA_SSH_E2E_ROOT=/home/tester/e2e-root`、
  `ZHIMA_SSH_E2E_PROJ=/home/tester/e2e-root/proj`）
- `TestE2ERemoteWorkspace`（main 包应用层全链路：密钥重连失败 →
  连接模态 → 密码直达 → 远程发现/改动/文件查看/轮询 → closeTransport 注销）

## 已知坑

- **Windows 自带 ssh-keyscan 太旧**：与 Ubuntu OpenSSH 10.2 的 KEX 协商
  失败（`unsupported KEX method sntrup761x25519-sha512@openssh.com`），
  known_hosts 要在 WSL 内抓：
  `wsl -d ssh_e2e_server -e bash -lc "ssh-keyscan -p 2222 -T 5 127.0.0.1 > <输出>"`
- **socket 激活**：Ubuntu 新版 openssh-server 默认 `ssh.socket`（监听 22，
  config 里 Port 无效），必须 `disable --now ssh.socket` 再用 `ssh.service`
  daemon 模式，Port 才生效。
- **VM 闲置关机**：测试报 `dial tcp ... refused` 时先唤醒发行版再跑。
- **x/crypto 与 OpenSSH 10.2 协商**：x/crypto v0.57 有共同 KEX
  （curve25519 等），Go 客户端连接无障碍；host key 出示哪把（RSA/ECDSA/
  Ed25519）由协商决定，指纹断言按集合包含。
- **换测试密钥必须按注释整行替换 authorized_keys**：append-if-missing
  会被旧同名注释行（zhima-e2e）骗过——grep 命中旧 key 的行就跳过追加，
  新公钥实际未授权，`TestE2EKeyAuth` 报 `no supported methods remain`
  而密码类用例照常通过（误导排查方向）。
