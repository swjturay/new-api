package quickstart_setting

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/setting/config"
)

const CatalogOptionKey = "quickstart_setting.catalog"

type QuickstartSetting struct {
	Catalog string `json:"catalog"`
}

type PlatformInstall struct {
	Unsupported   bool   `json:"unsupported,omitempty"`
	ButtonLabel   string `json:"button_label,omitempty"`
	URL           string `json:"url,omitempty"`
	AltButton     string `json:"alt_button,omitempty"`
	AltURL        string `json:"alt_url,omitempty"`
	CommandTitle  string `json:"command_title,omitempty"`
	Command       string `json:"command,omitempty"`
	CopyCommand   string `json:"copy_command,omitempty"`
	Note          string `json:"note,omitempty"`
	FallbackAgent string `json:"fallback_agent,omitempty"`
}

type AgentForm struct {
	ID            string                      `json:"id"`
	Label         string                      `json:"label"`
	NeedsOS       bool                        `json:"needs_os"`
	SourceTag     string                      `json:"source_tag,omitempty"`
	ByOS          map[string]PlatformInstall  `json:"by_os,omitempty"`
	CrossPlatform *PlatformInstall            `json:"cross_platform,omitempty"`
}

type Agent struct {
	ID                  string            `json:"id"`
	Name                string            `json:"name"`
	Subtitle            string            `json:"subtitle"`
	ConfigMode          string            `json:"config_mode"` // "one_click" | "gui" | "env"
	SetupAgentID        string            `json:"setup_agent_id,omitempty"`
	SupportsModelPicker bool              `json:"supports_model_picker,omitempty"`
	LaunchHint          map[string]string `json:"launch_hint,omitempty"`
	LaunchCommandForms  []string          `json:"launch_command_forms,omitempty"`
	Prompts             []string          `json:"prompts,omitempty"`
	Forms               []AgentForm       `json:"forms"`
}

type TipItem struct {
	Title       string `json:"title"`
	Description string `json:"description"`
}

type FaqItem struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

type Catalog struct {
	Agents []Agent   `json:"agents"`
	Tips   []TipItem `json:"tips"`
	Faqs   []FaqItem `json:"faqs"`
}

var defaultQuickstartSetting = QuickstartSetting{
	Catalog: "",
}

var quickstartSetting = defaultQuickstartSetting

func init() {
	config.GlobalConfig.Register("quickstart_setting", &quickstartSetting)
}

func GetQuickstartSetting() *QuickstartSetting {
	return &quickstartSetting
}

func DefaultCatalog() Catalog {
	return Catalog{
		Agents: []Agent{
			{
				ID:           "codex",
				Name:         "Codex",
				Subtitle:     "Desktop / CLI / 插件",
				ConfigMode:   "one_click",
				SetupAgentID: "codex",
				LaunchHint: map[string]string{
					"desktop": "打开 Codex App 并选择当前代码目录即可开始对话",
					"cli":     "codex",
					"plugin":  "在 VS Code 侧边栏打开 OpenAI Codex 面板即可开始",
				},
				LaunchCommandForms: []string{"cli"},
				Prompts: []string{
					"帮我梳理当前项目的目录结构与核心入口文件",
					"检查当前 git diff 中可能存在的边界条件或并发隐患",
				},
				Forms: []AgentForm{
					{
						ID:        "desktop",
						Label:     "Desktop 桌面端",
						NeedsOS:   true,
						SourceTag: "官方桌面端下载",
						ByOS: map[string]PlatformInstall{
							"windows": {
								ButtonLabel: "前往官网下载 Windows 版",
								URL:         "https://chatgpt.com/download",
								AltButton:   "Microsoft Store",
								AltURL:      "https://apps.microsoft.com/",
								Note:        "官方 ChatGPT / Codex 桌面端，支持 Windows 10 / 11（x64 / ARM64）。",
							},
							"macos": {
								ButtonLabel: "前往官网下载 macOS DMG",
								URL:         "https://chatgpt.com/download",
								Note:        "官方 DMG 安装包，支持 Apple Silicon（M 系列）与 Intel Mac。",
							},
							"linux": {
								ButtonLabel: "前往官网获取 Linux 预览包",
								URL:         "https://chatgpt.com/download",
								Note:        "官方提供 .deb / .rpm 预览包；Linux 终端开发亦可选择上方「CLI 命令行」形态。",
							},
						},
					},
					{
						ID:        "cli",
						Label:     "CLI 命令行",
						NeedsOS:   true,
						SourceTag: "官方包管理器安装",
						ByOS: map[string]PlatformInstall{
							"windows": {
								CommandTitle: "PowerShell（需 Node.js 18+）",
								Command:      "npm install -g @openai/codex",
								Note:         "通过 npm 官方源全局安装，无需单独下载安装包。",
							},
							"macos": {
								CommandTitle: "Terminal（npm 或 Homebrew）",
								Command:      "npm install -g @openai/codex\n# 或使用 Homebrew：\nbrew install --cask codex",
								CopyCommand:  "npm install -g @openai/codex",
								Note:         "推荐通过 npm 或 Homebrew 官方源安装。",
							},
							"linux": {
								CommandTitle: "Terminal（需 Node.js 18+）",
								Command:      "npm install -g @openai/codex",
								Note:         "通过 npm 官方源全局安装。",
							},
						},
					},
					{
						ID:        "plugin",
						Label:     "VS Code 插件",
						NeedsOS:   false,
						SourceTag: "官方插件市场（跨平台通用）",
						CrossPlatform: &PlatformInstall{
							ButtonLabel: "打开 VS Code 插件市场",
							URL:         "https://marketplace.visualstudio.com/",
							Note:        "在 VS Code / Cursor 扩展面板直接搜索并安装「OpenAI Codex」官方插件即可，三平台通用，无需手动下载安装包。",
						},
					},
				},
			},
			{
				ID:           "claude",
				Name:         "Claude Code",
				Subtitle:     "CLI / VS Code 插件",
				ConfigMode:   "one_click",
				SetupAgentID: "claude",
				LaunchHint: map[string]string{
					"cli":    "claude",
					"plugin": "在 VS Code 扩展面板打开 Claude Code 即可开始对话",
				},
				LaunchCommandForms: []string{"cli"},
				Prompts: []string{
					"阅读当前仓库并总结架构设计要点",
					"为当前修改的模块补充核心单元测试",
				},
				Forms: []AgentForm{
					{
						ID:        "cli",
						Label:     "CLI 命令行",
						NeedsOS:   false,
						SourceTag: "官方 npm 安装（跨平台通用）",
						CrossPlatform: &PlatformInstall{
							CommandTitle: "Terminal / PowerShell（需 Node.js 18+）",
							Command:      "npm install -g @anthropic-ai/claude-code",
							Note:         "官方通过 npm 跨平台分发，Windows / macOS / Linux 命令一致。",
						},
					},
					{
						ID:        "plugin",
						Label:     "VS Code 插件",
						NeedsOS:   false,
						SourceTag: "官方插件市场（跨平台通用）",
						CrossPlatform: &PlatformInstall{
							ButtonLabel: "打开 VS Code 插件市场",
							URL:         "https://marketplace.visualstudio.com/",
							Note:        "在 VS Code 扩展商店搜索安装官方「Claude Code」插件，与 CLI 共享同一份 ~/.claude/settings.json 网关配置。",
						},
					},
				},
			},
			{
				ID:                  "opencode",
				Name:                "OpenCode",
				Subtitle:            "Desktop / CLI",
				ConfigMode:          "one_click",
				SetupAgentID:        "opencode",
				SupportsModelPicker: true,
				LaunchHint: map[string]string{
					"desktop": "启动 OpenCode Desktop，在右上角选择已配置的模型即可开始",
					"cli":     "opencode",
				},
				LaunchCommandForms: []string{"cli"},
				Prompts: []string{
					"分析当前目录下的报错日志并定位根因",
					"帮我重构这个模块并保持对外接口不变",
				},
				Forms: []AgentForm{
					{
						ID:        "desktop",
						Label:     "Desktop 桌面端",
						NeedsOS:   true,
						SourceTag: "官方桌面端下载",
						ByOS: map[string]PlatformInstall{
							"windows": {
								ButtonLabel: "前往官网下载 Windows (.exe)",
								URL:         "https://opencode.ai/download",
								AltButton:   "GitHub Releases",
								AltURL:      "https://github.com/anomalyco/opencode/releases",
								Note:        "官方提供 Windows x64 安装包（opencode-desktop-win-x64.exe）。",
							},
							"macos": {
								ButtonLabel:  "前往官网下载 macOS (.dmg)",
								URL:          "https://opencode.ai/download",
								CommandTitle: "或通过 Homebrew Cask 安装",
								Command:      "brew install --cask opencode-desktop",
								Note:         "官方提供 Apple Silicon 与 Intel 版本 DMG。",
							},
							"linux": {
								ButtonLabel: "GitHub Releases 获取 Linux 包",
								URL:         "https://github.com/anomalyco/opencode/releases",
								Note:        "官方 Releases 提供 .deb / .rpm / .AppImage 三种格式。",
							},
						},
					},
					{
						ID:        "cli",
						Label:     "CLI 命令行",
						NeedsOS:   true,
						SourceTag: "官方 npm / 脚本安装",
						ByOS: map[string]PlatformInstall{
							"windows": {
								CommandTitle: "PowerShell（需 Node.js 18+）",
								Command:      "npm i -g @opencode/cli@latest",
								Note:         "通过 npm 官方包安装。",
							},
							"macos": {
								CommandTitle: "Terminal（npm 或官方脚本）",
								Command:      "npm i -g @opencode/cli@latest\n# 或：\ncurl -fsSL https://opencode.ai/v2/install | bash",
								CopyCommand:  "npm i -g @opencode/cli@latest",
								Note:         "推荐 npm 或官方脚本安装。",
							},
							"linux": {
								CommandTitle: "Terminal（npm 或官方脚本）",
								Command:      "npm i -g @opencode/cli@latest\n# 或：\ncurl -fsSL https://opencode.ai/v2/install | bash",
								CopyCommand:  "npm i -g @opencode/cli@latest",
								Note:         "推荐 npm 或官方脚本安装。",
							},
						},
					},
				},
			},
			{
				ID:         "zcode",
				Name:       "ZCode",
				Subtitle:   "Desktop 桌面端",
				ConfigMode: "gui",
				LaunchHint: map[string]string{
					"desktop": "打开 ZCode → 选择刚配置的自定义模型即可开始编码",
				},
				Prompts: []string{
					"帮我解释这个文件的核心数据流与调用关系",
					"给当前接口补充输入校验与错误处理",
				},
				Forms: []AgentForm{
					{
						ID:        "desktop",
						Label:     "Desktop 桌面端",
						NeedsOS:   true,
						SourceTag: "官方桌面端下载",
						ByOS: map[string]PlatformInstall{
							"windows": {
								ButtonLabel:  "前往 ZCode 官网下载",
								URL:          "https://zcode.z.ai",
								CommandTitle: "或使用 winget 安装",
								Command:      "winget install --id ZhipuAI.ZCode",
								Note:         "支持 Windows 官方安装器或 winget 命令行安装。",
							},
							"macos": {
								ButtonLabel: "前往 ZCode 官网下载 macOS 版",
								URL:         "https://zcode.z.ai",
								AltButton:   "GitHub Releases",
								AltURL:      "https://github.com/zai-org/ZCode/releases",
								Note:        "从官网或 GitHub Releases 获取最新 macOS 安装包。",
							},
							"linux": {
								ButtonLabel: "GitHub Releases 下载 Linux 版",
								URL:         "https://github.com/zai-org/ZCode/releases",
								Note:        "从官方仓库 Releases 获取对应架构 Linux 构建包。",
							},
						},
					},
				},
			},
			{
				ID:         "workbuddy",
				Name:       "WorkBuddy",
				Subtitle:   "Desktop 桌面端",
				ConfigMode: "gui",
				LaunchHint: map[string]string{
					"desktop": "打开 WorkBuddy，在模型下拉栏切换至已添加的自定义网关模型即可使用",
				},
				Prompts: []string{
					"帮我把这份会议纪要整理成待办事项清单",
					"阅读这段代码并输出一份简洁的说明文档",
				},
				Forms: []AgentForm{
					{
						ID:        "desktop",
						Label:     "Desktop 桌面端",
						NeedsOS:   true,
						SourceTag: "官方桌面端下载",
						ByOS: map[string]PlatformInstall{
							"windows": {
								ButtonLabel:  "前往官网下载 Windows 版",
								URL:          "https://www.workbuddy.ai/",
								CommandTitle: "或使用 winget 安装",
								Command:      "winget install -e --id Tencent.WorkBuddy.Global",
								Note:         "支持 Windows 10 / 11，亦可在 Microsoft Store 搜索安装。",
							},
							"macos": {
								ButtonLabel: "前往官网下载 macOS DMG",
								URL:         "https://www.workbuddy.ai/",
								Note:        "官方 Universal DMG，同时支持 Apple Silicon 与 Intel Mac。",
							},
							"linux": {
								Unsupported:   true,
								ButtonLabel:   "暂未提供原生 Linux 包",
								URL:           "https://www.workbuddy.ai/",
								Note:          "WorkBuddy 官方目前仅提供 Windows 与 macOS 桌面端；Linux 环境建议改用 OpenCode 或 Codex CLI。",
								FallbackAgent: "opencode",
							},
						},
					},
				},
			},
			{
				ID:         "dsh",
				Name:       "DSH",
				Subtitle:   "DeepSeekHarness",
				ConfigMode: "env",
				LaunchHint: map[string]string{
					"cli": "浏览器打开 http://127.0.0.1:3080 即可使用 DSH Web 工作台",
				},
				Prompts: []string{
					"列出当前仓库所有 TODO 并按优先级整理",
					"帮我编写一段自动化测试脚本",
				},
				Forms: []AgentForm{
					{
						ID:        "cli",
						Label:     "npx 启动（免安装）",
						NeedsOS:   false,
						SourceTag: "官方 npm 包（跨平台通用）",
						CrossPlatform: &PlatformInstall{
							CommandTitle: "Terminal / PowerShell（需 Node.js 18+）",
							Command:      "npx @deepseek-ai/dsh web",
							AltButton:    "查看官方仓库",
							AltURL:       "https://github.com/deepseek-ai/deepseek-harness",
							Note:         "官方通过 npm 直接分发，Windows / macOS / Linux 均可免安装直接启动。",
						},
					},
				},
			},
		},
		Tips: []TipItem{
			{
				Title:       "按任务选模型更高效",
				Description: "日常编码与改 Bug 优先用主力代码模型，复杂方案设计切换深度推理，批量整理文档用轻量高速模型。",
			},
			{
				Title:       "适时新开会话保持专注",
				Description: "切换不同需求或上下文过长时，开启新会话或执行会话压缩，可明显提升响应速度与回答准确度。",
			},
			{
				Title:       "妥善保管个人 API Key",
				Description: "请勿将密钥写入 Git 仓库或共享给他人；如需更换或吊销，可随时前往「令牌管理」一键重置。",
			},
		},
		Faqs: []FaqItem{
			{
				Question: "Windows PowerShell 提示脚本执行受限怎么办？",
				Answer:   "页面提供的一键配置命令已采用内存执行方式，通常无需修改全局策略。如手动保存 .ps1 后执行被拦截，可在当前终端先执行 Set-ExecutionPolicy -Scope Process Bypass。",
			},
			{
				Question: "本机开启了代理环境变量，导致客户端连不上网关？",
				Answer:   "请将网关域名加入直连列表：配置环境变量 NO_PROXY=ai.2ray.wang,localhost,127.0.0.1，避免请求被本地代理转发失败。",
			},
			{
				Question: "执行一键配置后，如何恢复原来的客户端配置文件？",
				Answer:   "脚本每次更新前都会自动备份原配置（文件名含 .aigw-backup-时间戳）。在原命令末尾追加 --list-backups 查看备份列表，再使用 --restore <备份文件> 即可无损恢复。",
			},
			{
				Question: "调用时提示 401 / 403 或提示无可用模型怎么排查？",
				Answer:   "请先核对令牌状态是否启用且未过期，并确认接口地址以 /v1 结尾（Anthropic 协议不带 /v1）。如仍无法调用，请联系平台管理员核查账号权限。",
			},
		},
	}
}

func ValidateCatalog(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var catalog Catalog
	if err := json.Unmarshal([]byte(trimmed), &catalog); err != nil {
		return fmt.Errorf("invalid quickstart catalog JSON: %w", err)
	}
	if len(catalog.Agents) == 0 {
		return errors.New("quickstart catalog must include at least one agent")
	}
	seenAgents := make(map[string]struct{}, len(catalog.Agents))
	for _, agent := range catalog.Agents {
		id := strings.TrimSpace(agent.ID)
		if id == "" {
			return errors.New("quickstart catalog agent id cannot be empty")
		}
		if _, dup := seenAgents[id]; dup {
			return fmt.Errorf("duplicate quickstart agent id: %s", id)
		}
		seenAgents[id] = struct{}{}
		if len(agent.Forms) == 0 {
			return fmt.Errorf("quickstart agent %s must include at least one form", id)
		}
	}
	return nil
}

func GetCatalog() Catalog {
	raw := strings.TrimSpace(quickstartSetting.Catalog)
	if raw == "" {
		return DefaultCatalog()
	}
	var catalog Catalog
	if err := json.Unmarshal([]byte(raw), &catalog); err != nil || len(catalog.Agents) == 0 {
		return DefaultCatalog()
	}
	fallback := DefaultCatalog()
	if len(catalog.Tips) == 0 {
		catalog.Tips = fallback.Tips
	}
	if len(catalog.Faqs) == 0 {
		catalog.Faqs = fallback.Faqs
	}
	return catalog
}
