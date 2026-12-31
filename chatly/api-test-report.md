# Chatly 74 API 操作验收报告

日期：2026-12-11；复测基础提交：`8228fa9`。仅针对本机开发环境与随机新建的测试数据，未重建数据库、未清空共享Redis、未向现有用户发消息。

## 最新复测（2026-12-11 13:51，Asia/Tokyo）

- 重新执行 `python3 chatly/scripts/ui-integration.py`，真实组件与本机服务联调通过：14组场景、74/74 API成功覆盖、40次预期拒绝，测试对象清理错误为0。
- 角色覆盖群主、管理员权限0/4/8/16/32/63、普通成员、非成员，以及群主转让、管理员降级和移除成员后的权限变化。
- 两组各50个并发请求分别验证Access Token本地过期和服务端401恢复，每组只触发一次真实刷新；未发现新的缺陷，无需修改业务代码。
- 常规测试182项通过、2项默认跳过；本报告的集成用例已单独启用并通过。TypeScript检查及生产构建通过。
- 本次使用实际Vue组件、真实Store/HTTP与服务端，happy-dom只提供DOM/布局模拟；未重新执行浏览器手工验收、独立WebSocket用例、媒体设备及压测。下方浏览器与已修复问题保留此前验收记录。
- 逐项表已按本次 `.tmp/api-scenarios/results.json` 更新，原始结果不含凭证。

## 结果与验证层次

- 用户清单74/74 API均有真实成功请求：由实际Vue组件事件/方法、ChatStore、ApiClient、分页适配器或转发流程发起，不模拟业务响应。自动流程（刷新令牌、标记已读、列表同步）通过客户端实际代码执行。
- 本轮14组完整流程通过；权限及失败分支产生40次预期拒绝。请求级结果只保存端点、阶段、成功/错误码，不保存密码或令牌。
- 常规Vitest：182项通过、2项按环境默认跳过；其中本报告的74API集成用例已通过专用启动器另行显式执行。另一项独立WebSocket消息用例本轮未重新启用，不将它计作通过。
- `npm run build`通过，`git diff --check`通过。
- 此前群主、仅编辑资料权限的管理员、普通成员与非成员，另在Edge真实页面中验证；其余管理员权限组合由真实组件及服务联调验证。全部74项并非逐个用鼠标手工提交。

## 此前确认并修复的问题

| 问题 | 触发及原行为 | 修正与回归 |
| --- | --- | --- |
| 搜索结果串到新查询 | 用户搜索响应延迟，切换到群搜索后旧用户结果覆盖新结果 | 关键字/国家码/模式变化同步使旧请求失效；组件销毁后不发布，真实浏览器及受控请求回归通过 |
| 群搜索加载更多重复/串页 | 连点可并行请求同页，旧页返回还可能拼入新关键字结果 | 初搜及加载更多复用请求代次、busy和固定旧页，按conv_id去重；51个真实公开群分页、重复点击和空搜索通过 |
| 设置页错误不消失 | 第一次断网，重试读取成功后仍显示旧offline错误 | 每次加载先清错误，只接收最新代次结果；浏览器模拟断网后真实请求重试通过 |
| 旧配置覆盖保存结果 | 旧配置读取延迟，关闭通知预览成功后旧响应恢复开关 | 写入开始及完成时使此前读取失效；只发布当前代次配置，浏览器真实保存及乱序回归通过 |

黑名单业务保持仓库既定规则：禁止双方好友申请，不将已有私聊变成消息发送拦截。测试验证此规则，拉黑确认文案已明确，未修改服务端权限策略。

## 端到端场景

1. PASS — registration: four independent accounts through AuthView; validation and automatic bootstrap
2. PASS — profile, false/zero/empty settings, account and phone searches, and privacy rejection
3. PASS — friend applications: reject, reapply, accept; sender history and private conversation
4. PASS — blacklist restricts friend requests, preserves existing conversation access and can be removed
5. PASS — create group with invited friend; invalid empty name and no duplicate submit
6. PASS — real group search pagination: 51 groups, merged pages, duplicate click and empty search
7. PASS — group discovery, rejected application, reapply and approval through displayed controls
8. PASS — administrator rights 0/4/8/16/32/63: controls and service rejection agree
9. PASS — member and global mute restrictions, expiry and restoration
10. PASS — real messages: send, read, edit, pin/unpin, forward, delete and recall
11. PASS — conversation commands, totals, clearing and filtered history
12. PASS — ownership transfer, owner downgrade, leave, removal and dissolved group rejection
13. PASS — friend deletion and incremental tombstone
14. PASS — token refresh, login/logout, device removal, password change/reset and account deletion

## 此前真实浏览器补充（本次未重跑）

- 群主显示编辑、审批、全员禁言、群设置与解散入口。
- admin_rights=8的管理员只拥有资料/公告编辑入口，没有审批、全员禁言或群主专属配置。
- 普通成员没有管理入口；非成员打开测试群面板返回“不是有效会话成员”，清空旧资料。
- 延迟真实用户搜索响应后完成群搜索，旧用户结果不会恢复。
- 注入一次offline后重试设置加载，错误从offline变为空，配置正常展示。
- 延迟旧配置响应，实际保存notify_preview=false后再释放旧响应，开关保持false。
- 其他四种管理员组合、禁言到期、51群分页及密码/设备生命周期见自动组件联调；本轮未重做真实麦克风、文件选择器、多设备网络和生产规模压测。

## 逐项请求证据

成功/拒绝次数仅统计component阶段，排除测试数据准备和清理；次数不是性能指标。“拒绝”是场景预期的业务/认证错误。

| API | 成功请求 | 预期拒绝 | 结果 |
| --- | ---: | ---: | --- |
| `open/user/sign_up` | 4 | 0 | PASS |
| `open/user/sign_in` | 2 | 0 | PASS |
| `open/user/send_code` | 5 | 0 | PASS |
| `open/user/reset_password` | 1 | 0 | PASS |
| `open/user/refresh_token` | 2 | 0 | PASS |
| `api/user/sign_out` | 1 | 0 | PASS |
| `api/user/update_password` | 1 | 0 | PASS |
| `api/user/delete` | 1 | 0 | PASS |
| `api/user/update` | 5 | 0 | PASS |
| `api/user/detail` | 64 | 0 | PASS |
| `api/user/search` | 2 | 1 | PASS |
| `api/user/config` | 167 | 0 | PASS |
| `api/user/update_config` | 5 | 0 | PASS |
| `api/user/device_list` | 12 | 0 | PASS |
| `api/user/remove_device` | 1 | 0 | PASS |
| `api/friend/send_request` | 2 | 1 | PASS |
| `api/friend/request_list` | 3 | 0 | PASS |
| `api/friend/accept_request` | 1 | 0 | PASS |
| `api/friend/reject_request` | 1 | 0 | PASS |
| `api/friend/delete` | 1 | 0 | PASS |
| `api/friend/list` | 64 | 0 | PASS |
| `api/friend/detail` | 2 | 0 | PASS |
| `api/friend/update_remark` | 2 | 0 | PASS |
| `api/friend/relation` | 2 | 0 | PASS |
| `api/friend/block` | 1 | 0 | PASS |
| `api/friend/unblock` | 1 | 0 | PASS |
| `api/friend/blocked_list` | 2 | 0 | PASS |
| `api/group/create` | 1 | 0 | PASS |
| `api/group/update` | 3 | 4 | PASS |
| `api/group/detail` | 59 | 1 | PASS |
| `api/group/list` | 82 | 0 | PASS |
| `api/group/search` | 4 | 0 | PASS |
| `api/group/send_request` | 2 | 0 | PASS |
| `api/group/request_list` | 9 | 0 | PASS |
| `api/group/accept_request` | 1 | 0 | PASS |
| `api/group/reject_request` | 1 | 0 | PASS |
| `api/group/add_member` | 1 | 0 | PASS |
| `api/group/remove_member` | 1 | 18 | PASS |
| `api/group/member_list` | 1 | 0 | PASS |
| `api/group/member_detail` | 1 | 0 | PASS |
| `api/group/self_detail` | 59 | 1 | PASS |
| `api/group/update_nickname` | 2 | 0 | PASS |
| `api/group/add_admin` | 7 | 6 | PASS |
| `api/group/remove_admin` | 2 | 0 | PASS |
| `api/group/transfer_ownership` | 1 | 0 | PASS |
| `api/group/mute_member` | 4 | 4 | PASS |
| `api/group/unmute_member` | 3 | 0 | PASS |
| `api/group/mute_all` | 1 | 0 | PASS |
| `api/group/unmute_all` | 1 | 0 | PASS |
| `api/group/notice` | 59 | 1 | PASS |
| `api/group/update_notice` | 2 | 0 | PASS |
| `api/group/config` | 59 | 1 | PASS |
| `api/group/update_config` | 4 | 0 | PASS |
| `api/group/leave` | 1 | 0 | PASS |
| `api/group/dissolve` | 1 | 0 | PASS |
| `api/conversation/list` | 173 | 0 | PASS |
| `api/conversation/pin` | 1 | 0 | PASS |
| `api/conversation/unpin` | 1 | 0 | PASS |
| `api/conversation/mute` | 1 | 0 | PASS |
| `api/conversation/unmute` | 1 | 0 | PASS |
| `api/conversation/mark_unread` | 1 | 0 | PASS |
| `api/conversation/unread_count` | 1 | 0 | PASS |
| `api/conversation/clear` | 1 | 0 | PASS |
| `api/msg/send` | 3 | 2 | PASS |
| `api/msg/mark_read` | 4 | 0 | PASS |
| `api/msg/recall` | 1 | 0 | PASS |
| `api/msg/update` | 1 | 0 | PASS |
| `api/msg/delete` | 1 | 0 | PASS |
| `api/msg/pin` | 1 | 0 | PASS |
| `api/msg/unpin` | 1 | 0 | PASS |
| `api/msg/forward` | 1 | 0 | PASS |
| `api/history/list` | 18 | 0 | PASS |
| `api/history/pinned_list` | 3 | 0 | PASS |
| `api/history/reader_list` | 1 | 0 | PASS |

## 复现与清理

先运行本机开发服务，在chatly目录执行：

```sh
python3 scripts/ui-integration.py
npm test
npm run build
```

启动器额外构建临时user/interfaces，随机服务名及Redis前缀隔离验证码和授权限流；friend/group/conversation/history/msg仍使用运行中的真实本机服务。不会移除或关闭本机已有服务的限流设置。happy-dom只补充布局尺寸，让真实虚拟列表能够渲染，不模拟业务API。

测试先清理群再撤销/删除所有者，最终清理用户、临时进程和本次前缀；最终运行cleanupErrors为空。开发过程中曾因测试清理顺序错误留下51个仅测试账号拥有的公开群，已通过原GroupService逐一解散，未恢复已注销账号或直接改业务表。浏览器4个临时用户和1个群也已清理。仅保留专用测试的软删除记录，不宣称物理清空数据库。
