# EasyTier Desktop

面向 Windows 和 macOS 的非官方 [EasyTier](https://github.com/EasyTier/EasyTier) 桌面客户端。可保存多套网络配置，查看节点是直连还是中继，以及每个节点的延迟、丢包率和收发流量。

> [!IMPORTANT]
> 本项目在 EasyTier 上游源码的基础上加入了[自定义补丁](patches/upstream-rpc/)，因此内置的核心和命令行工具与官方原版有所不同。

## 下载

[下载最新版本与校验文件](https://github.com/AkagiYui/easytier-desktop/releases/latest)

| 平台 | 安装版 | 单文件版 |
| --- | --- | --- |
| Windows x64 | Windows-x64-Setup.exe | Windows-x64.exe |
| macOS 13+ · Apple Silicon | — | ZIP（已公证） |

桌面端独立使用[语义化版本](https://semver.org/lang/zh-CN/)。在「设置与关于」中可查看桌面端和内置 EasyTier 的版本。从桌面端 `0.2.0` 起，发布说明会标明核心版本，随附的 `build-manifest.json` 还会记录上游提交和各安装包的 SHA-256 校验值。

Windows 版未做发行者签名。macOS 请下载 Release 中的 ZIP，解压后将应用拖入「应用程序」。包内应用已使用 Developer ID 签名并通过 Apple 公证。

## 界面预览

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/screenshots/overview-dark.png">
  <img alt="连接概览，三个网络同时运行，七个对端在线，下方展示收发速率、节点数量、延迟和丢包率" src=".github/screenshots/overview-light.png">
</picture>

<details>
<summary>我的网络</summary>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/screenshots/networks-dark.png">
  <img alt="管理已保存的网络，单独设置启动时连接、应用配置或导出 TOML" src=".github/screenshots/networks-light.png">
</picture>

</details>

<details>
<summary>在线节点</summary>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/screenshots/nodes-dark.png">
  <img alt="按网络查看节点的虚拟 IP、直连或中继状态、延迟、丢包率和流量" src=".github/screenshots/nodes-light.png">
</picture>

</details>

<details>
<summary>编辑网络配置</summary>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/screenshots/editor-dark.png">
  <img alt="编辑网络名称、设备名称、地址分配、对端节点和监听地址" src=".github/screenshots/editor-light.png">
</picture>

</details>

## 连接第一个网络

1. Windows 打开应用后按系统提示授权。macOS 请先将应用拖入「应用程序」，首次打开时按提示前往「系统设置 → 通用 → 登录项与扩展」允许后台运行。系统也可能显示开发者名称。批准后会自动继续，通常无需在每次启动时重新授权。
2. 在 **我的网络** 中选择 **导入 TOML**，或点击 **新建网络**。手动配置时，各设备使用相同的网络名称和密钥，并填写可访问的对端节点地址。
3. 保存配置并点击 **连接**。在 **在线节点** 中确认对端上线，点击虚拟 IP 即可复制。

可在 **我的网络** 逐个连接多个网络。请为各网络分配不同的监听端口和不重叠的虚拟网段。点击 **连接概览** 中的对端数可直接查看相应网络的 **在线节点**，点击汇总数量可查看全部网络。

Windows 可收起到系统托盘。macOS 关闭窗口或按 ⌘W 后只保留菜单栏图标，网络继续运行。点击菜单栏图标，选择「显示主窗口」即可恢复。确认退出后会断开所有网络，配置和密钥加密保存在本机。

macOS 的后台权限和「登录后自动启动」是两个独立设置。允许后台运行后，只有桌面应用打开时才会组网。若关闭了后台权限或升级更换了网络组件，系统可能要求再次批准。

从旧版升级时，请先退出旧程序。首次启动会迁移当前用户的网络配置、密钥和自动连接设置，并保留原文件。迁移完成后，安装版和单文件版共用新配置。

Windows 遇到 Wintun 网卡标识故障（`0x1F / 0xC00002F0`）时，只为受影响的网络更换标识并重试一次。连接成功后会保存新标识。

需要自定义路由或访问权限时，可在网络配置中设置子网共享、端口转发、Magic DNS、ACL、WireGuard 门户和出口节点。
