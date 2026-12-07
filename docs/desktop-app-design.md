# apkgo 桌面版改造设计

> 状态：方案草案  
> 目标平台：macOS、Windows  
> 运行方式：纯本地桌面应用，无自建服务端

## 1. 背景与目标

apkgo 当前是一个 Go CLI，已经包含 APK/AAB/HarmonyOS 包解析、多商店并发上传、凭证检查、审核查询、商店资料管理、上传进度和本地历史等核心能力。

桌面版的目标不是重写或复制上传逻辑，而是在现有 Go 核心外增加本地数据层、任务管理层和图形界面，让非研发用户也能完成应用发布。

### 1.1 目标

- 支持 macOS 和 Windows。
- 不建设 apkgo 自有服务端，不上传凭证到第三方服务器。
- 桌面程序直接调用各应用商店官方 API。
- 直接复用现有 `pkg/` 代码，不维护第二份上传核心。
- 桌面模块只通过本地 `replace` 使用当前仓库源码，不从远端下载 apkgo 核心代码。
- 提供凭证管理、发布向导、实时进度、审核状态、商店资料和历史记录。
- 支持任务取消、失败渠道重试和结构化错误展示。
- 商店凭证以明文保存在本机 SQLite，不上传到任何服务端。

### 1.2 非目标

- 第一版不做团队协作、云端同步和网页管理后台。
- 第一版不保证软件退出后仍持续查询审核状态。
- 第一版不提供远程控制或开放本地 HTTP 服务。
- 第一版不改变现有 CLI 的命令和输出协议。

## 2. 当前项目能力

桌面端直接复用以下现有能力：

| 能力 | 当前实现参考 |
|---|---|
| 发布 APK/AAB/.app | `pkg/apkgo.Run` |
| 凭证和权限诊断 | `pkg/apkgo.Diagnose` |
| 查询审核状态 | `pkg/apkgo.QueryAudit` |
| 读取商店资料 | `pkg/apkgo.FetchListing` |
| APK 元数据解析 | `pkg/apk` |
| 商店资料解析与覆盖 | `pkg/listing` |
| 多商店并发上传 | `pkg/uploader` |
| 商店能力与配置字段 | `pkg/store.ConfigSchema` |
| 本地上传历史 | `pkg/history` |
| HTTP 诊断跟踪 | `pkg/httptrace` |

当前已覆盖的商店类型包括华为、HarmonyOS、荣耀、小米、OPPO、vivo、魅族、应用宝、三星、Google Play、蒲公英、fir 和自定义脚本。

## 3. 技术选型

### 3.1 桌面框架

采用 **Wails + React + TypeScript**。

原因：

- Wails 可以在同一个桌面进程中直接调用 Go 方法。
- 前端使用系统 WebView，不需要携带 Electron 的完整 Chromium。
- 不需要启动本地 HTTP 服务。
- Go 核心无需包装成 CLI 子进程，也不需要解析 stdout JSON。
- React 更适合复杂表单、任务列表、图片预览和多步骤发布向导。

不建议桌面端通过 `exec apkgo upload ...` 调用 CLI。子进程方案会增加进度解析、取消、错误恢复、凭证传递和跨平台路径处理的复杂度。

### 3.2 本地数据库

普通业务数据使用 SQLite，建议采用不依赖 CGO 的纯 Go 驱动。

数据库保存：

- 应用与发布配置。
- 发布任务和各商店执行结果。
- 审核状态快照。
- 商店资料草稿。
- 用户偏好和非敏感路径。
- 商店密钥、私钥正文、Service Account JSON 和 API Token 等凭证正文。

凭证可以直接由用户导入或填写，并统一以明文保存到本地数据库。数据库文件和备份始终留在用户电脑上。

### 3.3 凭证存储

- SQLite：直接保存账号配置和凭证正文。
- 不接入 macOS Keychain 或 Windows Credential Manager。
- 不增加凭证加密、主密钥管理或解密流程。

数据库中的凭证记录建议包含：

```text
profile_id
store
field_key
value
updated_at
```

Go 后端执行任务时直接从 SQLite 读取凭证，并在内存中构造 `config.Config`。用户进入账号编辑页面时，Go 后端从 SQLite 读取现有凭证并返回 React 前端，表单完整回填密钥、私钥正文、Service Account JSON 和 API Token，用户可以直接查看和修改。凭证只保存在当前编辑页面的内存状态中，关闭或离开页面时立即清理，不写入浏览器存储、前端持久化状态或日志。

这种方式实现最简单，也方便随数据库一起备份和迁移。由于数据库包含可直接读取的凭证，软件应明确提醒用户不要发送数据库文件，并确保数据库目录仅允许当前系统用户访问。

## 4. 总体架构

```text
React + TypeScript
  页面、表单、任务列表、图片预览
                │
                │ Wails Binding / Events
                ▼
Desktop Service（Go）
  CredentialService   SQLite 凭证读写
  PackageService      包解析与文件选择
  PublishService      发布任务、取消、重试
  AuditService        审核查询与轮询
  ListingService      商店资料读取与校验
  HistoryService      SQLite 历史记录
  LogService          本地日志和诊断导出
                │
                ▼
现有 apkgo Core（当前仓库本地源码）
  apkgo / store / uploader / listing / apk
                │
                ▼
各应用商店官方 API
```

应用没有 apkgo 自有服务端，但上传、凭证测试和审核查询仍需要访问各商店网络接口。

## 5. 仓库结构

桌面端使用独立 Go 子模块。除本设计文档外，所有桌面源码、前端资源、数据库迁移、测试、构建脚本和打包配置都放在新建的 `apps/desktop/` 目录中，不修改现有 `cmd/`、`pkg/`、根 `go.mod` 和 CLI 构建流程：

```text
apkgo/
├── cmd/                         # 现有 CLI
├── pkg/                         # 现有核心
├── apps/
│   └── desktop/
│       ├── go.mod
│       ├── main.go
│       ├── app.go
│       ├── internal/
│       │   ├── credentials/
│       │   ├── database/
│       │   ├── jobs/
│       │   ├── notifications/
│       │   ├── storemeta/       # 桌面表单元数据扩展
│       │   ├── stores/          # 桌面端商店注册入口
│       │   └── services/
│       ├── frontend/
│       │   ├── src/
│       │   └── package.json
│       ├── scripts/             # 桌面构建和本地校验
│       ├── tests/
│       └── wails.json
└── docs/
    └── desktop-app-design.md
```

桌面模块使用自己的模块名，并强制把 apkgo 核心解析到当前仓库：

```go
module apkgo-desktop

require github.com/KevinGong2013/apkgo/v4 v4.0.0

replace github.com/KevinGong2013/apkgo/v4 => ../..
```

模块地址在这里是现有 Go 包的标识。`replace => ../..` 保证编译时读取当前仓库源码，不从该地址下载 apkgo 代码，也不会在运行时连接该地址。

桌面构建脚本必须执行：

```bash
go list -m -json github.com/KevinGong2013/apkgo/v4
```

输出必须包含指向当前仓库根目录的 `Replace.Dir`，缺失或指向其他目录时立即终止构建。

根目录不需要增加 `go.work`，现有 `go.mod` 也不需要添加 Wails、SQLite、React 等依赖。开发、测试和构建命令全部在 `apps/desktop/` 中运行；构建时需要当前仓库的 `pkg/` 源码，发布后的桌面软件不需要源码。

## 6. 桌面目录内的适配

现有公开接口已经足够支持第一版桌面软件。以下适配全部在 `apps/desktop/` 中实现，不复制、不修改原有 Go 核心。

### 6.1 桌面端商店注册

商店通过各自包的 `init()` 注册。桌面端不依赖 `cmd` 包，而是在自己的注册文件中匿名导入现有商店包：

```go
// apps/desktop/internal/stores/register.go
package stores

import (
    _ "github.com/KevinGong2013/apkgo/v4/pkg/store/fir"
    _ "github.com/KevinGong2013/apkgo/v4/pkg/store/googleplay"
    // 其余商店包……
)
```

这些 import 通过 `go.mod` 的本地 `replace` 解析到当前仓库。新增商店时需要同步增加一个匿名 import，可以通过桌面测试检查注册列表，避免漏加。

### 6.2 桌面端配置字段元数据

现有 `store.FieldSchema` 已提供 `Key`、`Required` 和 `Desc`，桌面端先使用这些信息生成基础字段。密码类型、文件选择、分组和高级选项等 UI 信息由 `apps/desktop/internal/storemeta/` 中的本地覆盖表补充，不扩展核心结构体。

桌面端定义：

```go
type FieldUI struct {
    Type        string // text/password/file/json/number
    Placeholder string
    Default     string
    Group       string // 多选一凭证组
    Advanced    bool
}
```

需要表达以下关系：

- Service Account 正文和 Service Account 文件二选一。
- 华为新旧凭证方式二选一。
- vivo 沙箱字段只在启用沙箱时展示。
- 私钥、Token 和 Secret 直接写入 SQLite 凭证字段。
- 文件字段使用系统文件选择器。

未配置 UI 覆盖的新字段使用普通文本框兜底，因此核心增加字段后桌面端仍可使用，只需后续补充更合适的控件类型。

### 6.3 桌面进度适配器

实现 `GUIProgressManager` 和每商店 `GUIReporter`，满足现有 `uploader.ProgressManager` / `progress.Reporter` 接口。

建议事件：

```text
job.started
job.package_parsed
store.phase
store.progress
store.finished
job.finished
job.cancelled
```

进度事件必须线程安全。现有上传器会为多个商店并发启动 goroutine，事件回调不得阻塞上传线程。

### 6.4 发布任务管理器

`apkgo.Run` 是同步函数，但支持 `context.Context`。桌面层应异步包装：

```go
StartPublish(request) (jobID string, err error)
CancelPublish(jobID string) error
RetryStores(jobID string, stores []string) (newJobID string, err error)
GetJob(jobID string) (JobDTO, error)
```

运行时保存：

```go
type RunningJob struct {
    ID     string
    Cancel context.CancelFunc
    State  JobState
}
```

任务状态建议：

```text
draft → validating → uploading → submitted → completed
                  ↘ failed
                  ↘ cancelled
```

失败渠道重试必须创建新的尝试记录，不能覆盖原始执行结果。

### 6.5 审核查询关联

`store.UploadResult` 已包含 `ExternalID`，但桌面审核需要把不同商店的提交 ID 保存到历史记录中，并在后续查询时传回对应商店。

建议扩展审核任务：

```go
ExternalIDs map[string]string
```

这样荣耀等支持按提交 ID 查询的商店可以精确定位某次发布。

### 6.6 历史持久化

现有 CLI 在命令层写入 JSONL。桌面端不使用 CLI 的历史写入逻辑，而是在 `PublishService` 完成后写入 SQLite。

建议数据表：

```text
apps
credential_profiles
release_jobs
store_attempts
audit_snapshots
listing_drafts
settings
```

`store_attempts` 至少保存：

- 商店名称。
- 成功状态。
- 错误类别与错误信息。
- 执行时长。
- ExternalID。
- 是否 dry-run/sandbox。
- 提交的 listing 字段。

`credential_profiles` 直接保存商店账号和凭证正文，并通过 `profile_id`、`store` 和 `field_key` 区分不同账号及字段。

## 7. 页面设计

### 7.1 首页

- 最近发布任务。
- 审核中、通过、驳回数量。
- 已配置渠道数量。
- 快速发布入口。

### 7.2 渠道账号

- 商店卡片和配置状态。
- 动态凭证表单。
- 编辑账号时完整回填并展示已有凭证。
- 测试连接按钮，调用 `apkgo.Diagnose`。
- 商店开发者后台链接。
- 生产环境和沙箱标识。
- 删除凭证需要二次确认。

### 7.3 发布向导

1. 拖入 APK、AAB 或 HarmonyOS `.app`。
2. 展示应用名、包名、版本号和架构信息。
3. 根据包类型过滤可选商店。
4. 选择目标商店。
5. 填写更新说明。
6. 选择立即发布或定时发布。
7. 可选编辑商店资料。
8. 执行 dry-run 预检查。
9. 确认并正式上传。

### 7.4 上传任务

每个商店独立展示：

- 当前阶段。
- 已上传字节数和百分比。
- 耗时。
- 成功、失败或已存在。
- 结构化错误类别。
- 仅重试失败渠道。

### 7.5 审核中心

- 按应用、版本和发布日期筛选。
- 展示 reviewing / approved / rejected / withdrawn。
- 手动刷新。
- 软件打开期间定时轮询。
- 状态变化时发送系统通知。

### 7.6 商店资料

- 通用介绍和描述。
- 按商店覆盖。
- Icon 预览。
- 截图拖拽、排序和删除。
- 使用现有规则实时校验尺寸、格式、体积、数量和文字长度。
- 从支持的商店读取当前资料作为草稿。

### 7.7 设置与诊断

- 默认超时。
- 默认发布说明模板。
- 日志目录。
- HTTP Trace 开关。
- 导出脱敏诊断包。
- Hooks 高级设置。

## 8. 安全设计

- 商店凭证以明文保存在 SQLite，不上传到任何服务端。
- 数据库文件目录权限仅授予当前系统用户。
- 界面明确提示数据库包含敏感凭证，禁止发送或公开分享数据库及其备份。
- 只有专用的凭证编辑接口可以在用户主动进入编辑页时返回秘密正文；其他 Wails 读取响应 DTO 不包含凭证。
- 编辑页离开或关闭时清空凭证表单状态，不写入 localStorage、sessionStorage、状态持久化插件或前端日志。
- 日志禁止记录 Authorization、Cookie、私钥和 Service Account。
- HTTP Trace 默认关闭，并继续使用现有脱敏逻辑。
- 导出诊断信息前执行二次扫描和脱敏。
- Hooks 默认关闭；导入包含 Hooks 的旧配置时明确提示其可执行本地命令。
- 数据库和日志目录使用当前用户权限，不开放网络共享。
- 删除账号配置时同时删除数据库中的对应凭证记录。

## 9. 错误处理与重试

沿用现有错误分类：

| 类别 | 桌面端行为 |
|---|---|
| `success` | 标记完成 |
| `already_done` | 标记完成并提示版本已存在 |
| `network_retry` | 允许快速重试 |
| `store_busy` | 建议稍后重试 |
| `auth_failed` | 跳转到凭证配置 |
| `config_invalid` | 提示完善商店后台资料 |
| `policy_block` | 展示完整驳回原因，不自动重试 |
| `unknown` | 展示日志并允许手动重试 |

第一版不做无限自动重试，避免重复提交。自动重试最多一次且只适用于明确的网络错误，默认仍由用户确认。

## 10. 本地路径

建议使用系统标准目录：

### macOS

```text
~/Library/Application Support/apkgo-desktop/
~/Library/Logs/apkgo-desktop/
```

### Windows

```text
%APPDATA%\apkgo-desktop\
%LOCALAPPDATA%\apkgo-desktop\logs\
```

上传用的 APK 不复制进应用目录，只保存原始路径和必要元数据。商店资料草稿中的图片可复制到应用管理目录，避免原文件移动后失效。

## 11. 打包与发布

### macOS

- 分别构建 arm64 和 amd64，或制作 Universal App。
- 产物为 `.app` 和 `.dmg`。
- 使用 Developer ID 签名。
- 执行 Apple notarization。
- 首次版本不做自动更新，可从 GitHub Releases 手动下载。

### Windows

- 第一版优先提供 x86_64。
- 产物为安装程序和便携版 `.exe`。
- 使用 Authenticode 代码签名。
- 安装程序负责开始菜单和卸载入口。

macOS 必须在 macOS Runner 构建，Windows 必须在 Windows Runner 构建。桌面发布工作流与现有 CLI GoReleaser 工作流分离。

## 12. 测试策略

### 桌面 Go 核心

- 保留仓库根目录现有 `go test ./...`，验证共享核心不受影响。
- 在 `apps/desktop/` 内执行桌面模块的 `go test ./...`。
- 测试构建时 apkgo 模块的 `Replace.Dir` 必须指向当前仓库根目录。
- 桌面 Service 使用接口和假商店测试，不访问真实商店。
- 测试任务取消、部分失败、重试和数据库恢复。
- 测试凭证只保存在数据库和执行时内存中，不出现在日志或前端持久化状态中。
- 测试凭证的保存、读取、更新、删除和不同账号之间的隔离。
- 测试编辑页面能完整回填已有凭证，并在离开页面后清空前端内存状态。

### 前端

- 表单校验单元测试。
- 发布向导状态流测试。
- 进度事件和错误展示测试。
- 商店能力过滤测试。

### 桌面集成

- 使用 dry-run 做端到端冒烟测试。
- macOS 和 Windows 分别测试安装、启动、文件拖入和凭证保存。
- 正式上传只在受控账号和测试应用上人工执行。

## 13. 开发阶段

### 阶段一：核心准备

- 建立 Wails 子模块和强制本地解析的 `replace`。
- 在桌面目录中建立商店注册入口。
- 在桌面目录中建立配置字段 UI 元数据覆盖表。
- 建立 SQLite 凭证存储层。
- 实现桌面任务管理器和 GUI ProgressManager。
- 增加 `Replace.Dir` 构建检查，禁止 apkgo 核心解析到远端模块。

### 阶段二：可用版本

- 渠道账号配置与凭证检测。
- APK/AAB/.app 文件选择与解析。
- 发布向导。
- dry-run 和正式上传。
- 实时进度、取消和失败渠道重试。
- 本地历史。

### 阶段三：完整发布管理

- 审核中心与系统通知。
- 商店资料读取、编辑和图片校验。
- 定时发布。
- vivo 沙箱。
- URL 直传。

### 阶段四：发布质量

- 日志和脱敏诊断包。
- macOS 签名与 notarization。
- Windows 安装包与代码签名。
- 自动化构建和发布流程。

## 14. 第一版验收标准

- macOS 和 Windows 均能安装并启动。
- 不启动 apkgo 自有 HTTP 服务，不连接 apkgo 自有后端。
- 桌面模块通过本地 `replace` 使用当前仓库核心代码，`Replace.Dir` 检查通过后才能构建。
- 构建过程中不下载或使用远端 apkgo 核心代码。
- 除设计文档外，所有桌面程序改动都位于 `apps/desktop/`，现有 `cmd/`、`pkg/` 和根 `go.mod` 保持不变。
- 商店凭证能够以明文保存在本地数据库，但不得出现在日志和前端持久化状态中。
- 进入账号编辑页面时能够查看并修改已保存的完整凭证。
- 能配置至少一个商店并完成凭证诊断。
- 能解析 APK 并完成多商店 dry-run。
- 能完成正式上传并显示各商店实时状态。
- 能取消进行中的发布任务。
- 能保存历史并单独重试失败渠道。
- 应用重启后能恢复历史记录。
- 核心测试、桌面后端测试和前端测试全部通过。

## 15. 结论

推荐保持现有 apkgo CLI 和 `pkg/` 核心不变，只在同一仓库新增 `apps/desktop/` Wails 子模块。桌面端通过强制本地 `replace` 直接调用当前仓库核心，不复制 Go 代码，不通过 CLI 子进程，也不增加服务端。

第一步应在桌面目录内建立 Wails 子模块和本地模块解析检查，然后完成商店注册、配置字段 UI 元数据、SQLite 凭证存储和任务进度桥接。这些基础完成后，发布向导和审核中心都可以直接建立在现有 `apkgo.Run`、`Diagnose`、`QueryAudit` 和 `FetchListing` 之上，无需修改原有代码。
