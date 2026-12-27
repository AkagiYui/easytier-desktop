# EasyTier Desktop

面向 Windows 和 macOS 的非官方 [EasyTier](https://github.com/EasyTier/EasyTier) 桌面客户端。内置 EasyTier v2.7.2，可保存多套网络配置，查看节点是直连还是中继，以及每个节点的延迟、丢包率和收发流量。

## 下载

| 平台 | 安装包 | 免安装 |
| --- | --- | --- |
| Windows x64 | [Setup 安装包](https://github.com/AkagiYui/easytier-desktop/releases/download/v0.1.0-r13/EasyTier-Desktop-0.1.0-Windows-x64-Setup-R13.exe) | [便携版 EXE](https://github.com/AkagiYui/easytier-desktop/releases/download/v0.1.0-r13/EasyTier-Desktop-0.1.0-Windows-x64-Portable-R13.exe) |
| macOS 13+ · Apple Silicon | [DMG 磁盘映像](https://github.com/AkagiYui/easytier-desktop/releases/download/v0.1.0-r13/EasyTier-Desktop-0.1.0-macOS-arm64-R13.dmg) | [ZIP 压缩包](https://github.com/AkagiYui/easytier-desktop/releases/download/v0.1.0-r13/EasyTier-Desktop-0.1.0-macOS-arm64-R13.zip) |

[R13 测试版与校验文件](https://github.com/AkagiYui/easytier-desktop/releases/tag/v0.1.0-r13) · Windows 版未做发行者签名，macOS 版使用本地签名，未经 Apple 公证。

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

R17 起可在 **我的网络** 逐个连接多个网络。请为各网络分配不同的监听端口和不重叠的虚拟网段。R19 起，点击 **连接概览** 中的对端数可直接查看相应网络的 **在线节点**，点击汇总数量可查看全部网络。界面和 Helper 需配套更新。

Windows 可收起到系统托盘。macOS 从 R21 起关闭窗口或按 ⌘W 后只保留菜单栏图标，网络继续运行。点击菜单栏图标，选择「显示主窗口」即可恢复。确认退出后会断开所有网络，配置和密钥加密保存在本机。

需要自定义路由或访问权限时，可在网络配置中设置子网共享、端口转发、Magic DNS、ACL、WireGuard 门户和出口节点。
