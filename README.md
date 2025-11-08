# MCP Practice Demo

This directory provides a minimal Go implementation of a Model Context Protocol (MCP) server and client pair so you can see how the interaction works end-to-end.

## Structure
- `cmd/server`: HTTP JSON-RPC server that exposes a couple of demo resources and actions.
- `cmd/client`: CLI that connects to the server, lists resources, describes one, then performs a couple of actions.

## Running the demo
```bash
cd McpPractice

# Start the MCP server
GO111MODULE=on go run ./cmd/server
```

In a second terminal run the client,传入一个目标指令：
```bash
cd McpPractice
GO111MODULE=on go run ./cmd/client -goal "我想知道现在几点"
```

客户端会先调用 `listResources` 收集 MCP 服务端暴露的能力，然后根据 `-goal` 自动规划要使用的资源和 action；如果配置了 DeepSeek，会让 LLM 决策最合适的资源，否则使用本地启发式。规划结果再驱动后续的 `describeResource` 与 `performAction` 调用，模拟真实 MCP Client 的工作流。

To point the client at a different endpoint, use `-endpoint=http://host:port/rpc`.

### 可选：调用 DeepSeek LLM
客户端可以把资源详情发给 DeepSeek 模型生成中文摘要，并用 LLM 决策应该调用哪个资源/action。步骤：

```bash
export DEEPSEEK_API_KEY=sk-xxxx   # 你的 DeepSeek Key
cd McpPractice
GO111MODULE=on go run ./cmd/client -goal "帮我获取当前时间" -llm-model=deepseek-chat
```

如果没有设置 `DEEPSEEK_API_KEY`，客户端会跳过 LLM 摘要与 LLM Planner，改用内置启发式（例如 `goal` 包含 “时间” 时自动选择 `time` 资源）。
