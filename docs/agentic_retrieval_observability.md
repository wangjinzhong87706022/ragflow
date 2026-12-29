# Agentic 检索可观测性与强制工具调用改进

> 适用版本：RAGFlow v0.27.1（本仓库分支）
> 日期：2026-09-10

## 1. 背景与问题

在聊天助手的**思考模式（agentic search）**下，模型需要调用 `rag` 工具检索知识库后才能生成带引用的回答。实测发现：对"你知道溢洪道的平面布置图吗？"这类**对话式/模糊提问**，部分模型（如本地部署的 Qwen3.8-27B-Q4 GGUF）会**直接用自身知识回答而不调用工具**，导致：

- 回答没有任何引用（reference 为空）和引用图片；
- 模型可能编造 `[1][2][3]` 假引用标记；
- 用户无从知道"为什么没有引用"——整条链路对用户完全静默。

与旧版补全端点（普通检索路径，不走 agentic 分支）对比可见：普通路径检索正常、引用与图片齐全，差异只出在 agentic 分支的工具调用环节。

### 问题根因链（三层）

| 层级 | 环节 | 现状行为 |
|---|---|---|
| 1 | 模型未开启工具能力 | `LLMBundle.bind_tools` 只在服务器日志打一行 warning 即返回 |
| 2 | 模型收到工具但不调用 | 无任何记录，答案照常流式返回，think 区为空 |
| 3 | chat 配置保存时不校验 | 思考模式开启 + 模型不支持工具调用的组合可以被保存，配置陷阱 |

## 2. 优化方案

按治本 → 可解释 → 防再犯的顺序实施四项改动（互为补充，可组合）：

1. **强制首轮工具调用**（治本）：思考模式下首轮请求 `tool_choice="required"`，弱模型再"懒"也必须走一次检索管线；
2. **强化 sys_prompt 契约**（辅助）：把"需要证据时调用 rag"改为"任何问题必须先调用 rag"的强契约措辞；
3. **回答级可观测性**（可解释）：final chunk 携带 `tool_called` / `retrieved_chunks` / `bind_error`，前端对无检索回答显示黄色警示条；
4. **chat 保存时校验**（防再犯）：思考模式 + 绑定知识库 + 模型无工具能力时，保存界面直接报错阻断。

## 3. 实施详情（改动清单）

### 3.1 `rag/llm/chat_model.py` — 强制首轮工具调用

- `Base.__init__` 与 `LiteLLMBase.__init__` 新增 `self.force_first_tool = False` 标志；
- `Base.async_chat_streamly_with_tools` 与 `LiteLLMBase.async_chat_streamly_with_tools` 的轮次循环：
  - 首轮（`_round == 0`）当 `force_first_tool=True` 时使用 `tool_choice="required"`，后续轮次恢复 `"auto"`；
  - 每次 retry attempt 重新评估首轮 choice；
  - provider 拒绝 `required`（如旧版 llama.cpp server）时，在异常处理中回退为 `"auto"` 并打 warning，不中断整个调用；
- `LiteLLMBase._construct_completion_args`：`tool_choice` 改为透传调用方显式值（默认仍为 `"auto"`）。

### 3.2 `api/db/services/dialog_service.py` — rag_agent 启用强制 + 状态字段

- `rag_agent()` 中紧挨 `terminal_tools = {"rag"}` 之后：

  ```python
  if dialog.kb_ids and chat_mdl.is_tools and getattr(chat_mdl, "mdl", None) is not None:
      chat_mdl.mdl.force_first_tool = True
  ```

  仅在 agentic 聊天路径生效（agent 画布等场景不受影响）；绑定知识库为空时不强制（避免白烧一轮）。
- 流式路径 final chunk 新增观测字段：
  - `tool_called`：`outer_tool_started`，模型是否真的发起了工具调用；
  - `retrieved_chunks`：`len(rag_tools.kbinfos["chunks"])`，检索命中的 chunk 数；
  - `bind_error`（仅绑定失败时存在）：工具绑定失败的错误消息。

### 3.3 `api/db/services/llm_service.py` — bind_error 标志

`LLMBundle.bind_tools` 在模型不支持工具调用时，除日志 warning 外，在 bundle 上记录 `self.bind_error`，供上层（rag_agent final chunk）读取透出。

### 3.4 `rag/advanced_rag/agentic_rag.py` — sys_prompt 强化

`RAGTools.sys_prompt()` 由"需要证据时调用 rag"改为契约式措辞：声明模型自身知识不可替代 `rag` 工具、回答任何问题（包括"你知道吗"类模糊提问）前必须先调用 `rag`、禁止编造引用与文档 ID。对 is_tools=true 但判断力弱的模型有辅助效果；对 is_tools=false 的模型无效（工具未绑定，由 3.2 的守卫与 3.5 的校验兜底）。

### 3.5 `api/apps/restful_apis/chat_api.py` — 保存时校验

新增 `_validate_reasoning_tool_capability(req, current_chat, tenant_id, model_type)`：当满足**同时开启思考模式 + 绑定知识库 + 所选模型 `is_tools=false`** 时返回错误消息，阻断保存。接入三个保存入口：

- `POST /chats`（create）；
- `PUT /chats/<chat_id>`（update_chat）；
- `PATCH /chats/<chat_id>`（patch_chat）。

错误消息示例：

> Model `Qwen3.8-27B-Q4_K_M.gguf` does not support function call (tool use). Thinking mode requires the model to call the `rag` tool to search the knowledge base; with this model every answer will lack citations. Disable thinking mode for this chat or choose a tool-capable model.

### 3.6 前端 — 黄色警示条

- `web/src/interfaces/database/chat.ts`：`IMessage` 新增 `tool_called?` / `retrieved_chunks?` / `bind_error?` 字段；
- `web/src/components/next-message-item/index.tsx`：assistant 消息当 `bind_error` 存在或 `tool_called === false` 时，在回答下方渲染黄色警示条（`role="alert"`，流式进行中不显示）；
- `web/src/locales/en.ts` / `zh.ts`：新增 `chat.retrievalSkipped` 文案。

警示条判定：`bind_error` 优先（模型完全不支持工具），其次 `tool_called === false`（模型未调用检索工具）。`retrieved_chunks` 字段已透出，后续可在 UI 进一步区分"调了工具但没检索到"的场景。

> 前端零成本通路：`buildAssistantMessageFromAnswer` 中 `...omit(answer, 'reference')` 会把 final chunk 上的新字段自动展开到消息对象，无需改动流式处理代码。

## 4. 行为变化与兼容性

| 场景 | 改动前 | 改动后 |
|---|---|---|
| 思考模式 + 工具能力模型 + 模糊提问 | 可能不调工具，无引用 | 首轮强制调用，引用保证非空（检索得到时） |
| 思考模式 + 无工具能力模型 | 静默无引用 | 保存 chat 时直接报错；已保存的 chat 回答带 `bind_error` 黄条 |
| 工具能力模型拒绝调用 | 静默无引用 | 回答下方黄条提示"未发起工具调用" |
| provider 不支持 `tool_choice="required"` | — | 自动回退 `auto`，行为与改动前一致 |
| 非思考模式 / agent 画布 | 不受影响 | 不受影响（flag 仅在 rag_agent 路径置位） |

## 5. 验证情况

- Python 改动的 5 个文件通过 `python3 -m py_compile` 语法检查（当前环境无 `uv`/`ruff`，未跑 lint；建议后续补 `ruff check` 上述文件）；
- 前端 type-check / lint 因当前环境无 node/npm 未运行，建议在有前端工具链的环境补跑 `npm run type-check` 与 `npm run lint`；
- 建议的 A/B 功能验证：使用 Qwen 等弱工具判断力模型 + 对话式问题（如"你知道 XXX 吗"），预期：think 区出现 `[Tool loop]` agentic 日志 → 引用非空；构造一个不支持工具的模型 + 开思考模式保存 chat，预期保存被拒。

## 6. 后续可选优化

- 黄条文案区分"未调用工具"与"调用了工具但检索为空"两种原因；
- `retrieved_chunks` 在 UI 上展示（如"检索到 N 个片段"）；
- 模型管理页对 `features` 缺失 tools 的模型给出显式标识，减少配置陷阱。
