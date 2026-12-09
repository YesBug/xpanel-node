# 来源与许可

节点基于 cedar2025/Xboard-Node v1.13，提交为 `0a29338e1f102a462363ce3527417029f89bab28`，沿用其 README 指定的 Mozilla Public License 2.0。本仓库提供该节点的修改后源码，包括针对 XPanel 的控制面板同步、计量、限速和设备管理改动。[上游版本](https://github.com/cedar2025/Xboard-Node/tree/0a29338e1f102a462363ce3527417029f89bab28)

Go 依赖的版本和模块校验值位于 `go.mod` 和 `go.sum`。构建过程中会对以下上游模块应用本仓库的差异补丁，各依赖沿用各自的许可证。确切的模块到补丁映射在 Dockerfile 中。

- [XTLS/REALITY](https://github.com/XTLS/REALITY)
- [MetaCubeX/utls](https://github.com/MetaCubeX/utls)
- [XTLS/Xray-core](https://github.com/XTLS/Xray-core)
- [SagerNet/sing-box](https://github.com/SagerNet/sing-box)
- [SagerNet/sing-quic](https://github.com/SagerNet/sing-quic)
