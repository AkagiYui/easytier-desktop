# EasyTier Desktop

面向 Windows 和 macOS 的非官方 [EasyTier](https://github.com/EasyTier/EasyTier) 桌面客户端。可保存多套网络配置，查看节点是直连还是中继，以及每个节点的延迟、丢包率和收发流量。

## 下载

[下载最新版本与校验文件](https://github.com/AkagiYui/easytier-desktop/releases/latest)

| 平台 | 安装版 | 单文件版 |
| --- | --- | --- |
| Windows x64 | Windows-x64-Setup.exe | Windows-x64.exe |
| macOS 13+ · Apple Silicon | DMG | ZIP |

桌面端独立使用[语义化版本](https://semver.org/lang/zh-CN/)。在「设置与关于」中可查看桌面端和内置 EasyTier 的版本。从桌面端 `0.2.0` 起，发布说明会标明核心版本，随附的 `build-manifest.json` 还会记录上游提交和各安装包的 SHA-256 校验值。

Windows 版未做发行者签名，macOS 版使用本地签名，未经 Apple 公证。

## 界面预览

截图由客户端界面渲染，网络、设备和流量均为模拟数据。

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/screenshots/overview-dark.png">
  <img alt="连接概览，展示虚拟 IP、在线对端数、收发速率、节点数量、延迟和丢包率" src=".github/screenshots/overview-light.png">
</picture>

<details>
<summary>查看网络配置界面</summary>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/screenshots/editor-dark.png">
  <img alt="编辑网络名称、设备名称、地址分配、对端节点和监听地址" src=".github/screenshots/editor-light.png">
</picture>

</details>

## 连接第一个网络

1. 打开应用，按系统提示授权创建虚拟网卡。
2. 在 **我的网络** 中选择 **导入 TOML**，或点击 **新建网络**。手动配置时，各设备使用相同的网络名称和密钥，并填写可访问的对端节点地址。
3. 保存配置并点击 **连接**。在 **在线节点** 中确认对端上线，点击虚拟 IP 即可复制。

可在 **我的网络** 逐个连接多个网络。请为各网络分配不同的监听端口和不重叠的虚拟网段。点击 **连接概览** 中的对端数可直接查看相应网络的 **在线节点**，点击汇总数量可查看全部网络。

Windows 可收起到系统托盘。macOS 关闭窗口或按 ⌘W 后只保留菜单栏图标，网络继续运行。点击菜单栏图标，选择「显示主窗口」即可恢复。确认退出后会断开所有网络，配置和密钥加密保存在本机。

从旧版升级时，请先退出旧程序。首次启动会迁移当前用户的网络配置、密钥和自动连接设置，并保留原文件。迁移完成后，安装版和单文件版共用新配置。

Windows 遇到 Wintun 网卡标识故障（`0x1F / 0xC00002F0`）时，只为受影响的网络更换标识并重试一次。连接成功后会保存新标识。

需要自定义路由或访问权限时，可在网络配置中设置子网共享、端口转发、Magic DNS、ACL、WireGuard 门户和出口节点。
