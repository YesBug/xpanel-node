# xpanel-node

由 XPanel 管理的 Linux 节点程序。面板下发节点协议、用户和套餐限制，节点运行 Xray 或 sing-box，并向面板上报流量。

## 一键安装

在 XPanel 后台创建并启用托管机器，将节点绑定到这台机器。在节点 VPS 的交互终端执行以下命令。支持使用 systemd 的 Linux AMD64 和 ARM64，服务器需要 Bash、curl、SHA-256 校验工具与 flock。

```bash
curl -fsSL https://raw.githubusercontent.com/YesBug/xpanel-node/v0.1.0/install.sh | sudo bash
```

依次输入面板根地址、机器 ID 和 Machine Token。已有 root 权限时可省略 sudo。脚本从同一版本的 GitHub Release 下载程序和服务文件，核对 SHA-256 后启动服务并设置开机自启。默认使用 Xray。首次安装需要 sing-box 时，在命令末尾将 `sudo bash` 改为 `sudo bash -s -- --kernel singbox`。

在后台确认机器已经上线，并按节点协议开放 VPS 对应的 TCP 或 UDP 端口。域名解析由 DNS 服务商或已有的 DDNS 客户端维护。

```bash
xpanel-node -v
systemctl status xpanel-node
journalctl -u xpanel-node -n 50
```

## 配置与升级

配置文件为 `/etc/xpanel-node/config.yml`，机器凭证保存在仅 root 可读的 `/etc/xpanel-node/credentials.env`。轮换 Token 后更新该文件中的 `MACHINE_TOKEN` 并执行 `sudo systemctl restart xpanel-node`。可通过安装脚本的 `--panel` 和 `--machine-id` 预填首次安装参数，Token 在终端隐藏输入。

升级时执行目标版本 README 中的安装命令，安装器复用现有配置、凭证和数据目录。若服务启动失败，安装器恢复此前的程序和服务文件。

从旧的 `xboard-node` 或 Docker Compose 迁移时，在维护窗口停止旧进程、保留并备份配置、证书和流量数据，将原配置目录映射到 `/etc/xpanel-node`，核对凭证文件及自定义服务参数后再启动新服务。若原部署依赖 Compose 环境变量，请将面板地址、机器 ID、核心及凭证转换为新部署的配置和凭证文件。同一台机器只运行一个接管该节点的进程。

## 源码构建

在本仓库根目录运行。Dockerfile 会对固定版本的依赖应用 `patches/` 中的补丁，执行 Go 测试并构建节点程序。

```bash
docker build -t xpanel-node:local .
docker run --rm xpanel-node:local -v
```

节点代码基于 [Xboard-Node v1.13](https://github.com/cedar2025/Xboard-Node/tree/0a29338e1f102a462363ce3527417029f89bab28)。此分支包含 Reality 握手修复，以及与 XPanel 配套的限速、设备上限和流量上报改动。跨节点限速、设备名额和采集时间计费需要面板支持相应接口。节点沿用 [MPL-2.0](LICENSE)，第三方依赖和补丁来源见 [NOTICE.md](NOTICE.md)。
