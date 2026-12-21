# 串流控件动效

修改 `design/motion.json` 后，在项目根目录运行 `python3 scripts/sync-motion.py`，将生成的 CSS、Objective-C/C 头文件、Go 和 Kotlin 常量一同提交。CI 通过 `python3 scripts/sync-motion.py --check` 核对生成结果。

| 参数 | 用途 |
| --- | --- |
| controlMs | 悬停与选中状态的颜色过渡 |
| panelMs | 菜单、确认框与性能面板入场 |
| pressMs、pressedScale | 按压反馈与恢复 |
| panelScale、offset | 面板起始缩放与位移，采用各平台的逻辑坐标 |
| ease | 三次贝塞尔曲线。GDI 与 SDL 使用生成的采样表 |

各端保留各自的控件、绘制和输入处理。菜单项的可用性、操作回调与远程控制协议由原有业务代码决定。

- Web 的串流工具栏和触控栏共享 `stream-controls` 样式，菜单与设备管理共用下拉组件。按压缩放独立于定位变换。
- macOS 在 AppKit 控件图层上执行动画，命中区域保持固定。
- Windows 使用窗口线程上的定时器。弹窗淡入，工具栏局部重绘，过渡结束即停止定时器。
- Linux 使用 SDL 渲染循环为性能面板做淡入、缩放和位移。可通过环境变量 `XDESK_REDUCE_MOTION=1` 关闭。工具入口见[功能矩阵](feature-matrix.md)。
- Android 的控制面板保留 Material 底部抽屉和拖动吸附手势。工具按钮与修饰键共用 `HudSurface`，性能面板使用 Compose 动画。
