# Chatly API 与功能入口对照

本表核对用户提供的全部 API，区分可操作界面与自动协议流程。群管理按实时成员角色及权限显示，服务端最终授权；没有权限时隐藏按钮不代表缺少功能。

## 用户

| API | Chatly 功能入口 |
| --- | --- |
| `open/user/sign_up` | 登录页 → 立即注册 |
| `open/user/sign_in` | 登录页 → 账号/手机号登录 |
| `open/user/send_code` | 注册/找回密码 → 获取验证码 |
| `open/user/reset_password` | 登录页 → 忘记密码 |
| `open/user/refresh_token` | ApiClient 收到令牌失效后串行刷新并重试，无需手工按钮 |
| `api/user/sign_out` | 设置 → 账户安全 → 退出登录 |
| `api/user/update_password` | 设置 → 账户安全 → 修改密码 |
| `api/user/delete` | 设置 → 账户安全 → 注销账户 |
| `api/user/update` | 设置 → 编辑资料/更换头像 |
| `api/user/detail` | 本人资料、好友资料、消息名片和发送人资料 |
| `api/user/search` | 通讯录 → 添加朋友/群 → 账号或手机号搜索 |
| `api/user/config` | 设置 → 隐私与通知 |
| `api/user/update_config` | 设置 → 隐私与通知 → 各项开关/好友添加策略 |
| `api/user/device_list` | 设置 → 登录设备 |
| `api/user/remove_device` | 设置 → 登录设备 → 移除 |
| `api/user/issue_ws_token` | 自动建立及续签 WebSocket 连接 |

## 好友

| API | Chatly 功能入口 |
| --- | --- |
| `api/friend/send_request` | 通讯录 → 搜索用户 → 添加好友；用户名片 → 添加好友 |
| `api/friend/open_conversation` | 通讯录 → 点击好友，幂等打开私聊 |
| `api/friend/request_list` | 通讯录 → 新的朋友 → 收到/发出的申请 |
| `api/friend/accept_request` | 通讯录 → 新的朋友 → 接受 |
| `api/friend/reject_request` | 通讯录 → 新的朋友 → 拒绝 |
| `api/friend/delete` | 通讯录 → 好友 → 删除 |
| `api/friend/list` | 通讯录 → 好友；启动/手动刷新使用全量及增量同步 |
| `api/friend/detail` | 通讯录 → 好友 → 资料与备注 |
| `api/friend/update_remark` | 通讯录 → 好友 → 资料与备注 → 保存 |
| `api/friend/relation` | 打开好友资料时读取关系和黑名单状态 |
| `api/friend/block` | 通讯录 → 好友 → 拉黑 |
| `api/friend/unblock` | 设置 → 黑名单 → 移出 |
| `api/friend/blocked_list` | 设置 → 黑名单 |

## 群

| API | Chatly 功能入口 |
| --- | --- |
| `api/group/create` | 消息 → 新建聊天 → 发起群聊；通讯录 → 群聊 → 发起群聊 |
| `api/group/member_task_status` | 群资料 → 成员任务进度，按任务查看异步邀请结果 |
| `api/group/update` | 群聊信息 → 编辑群资料 |
| `api/group/detail` | 通讯录群列表、群聊信息及聊天标题刷新 |
| `api/group/card` | 消息群名片 → 当前基础资料、本人角色、入群方式与申请状态；未加入不读取成员/公告/设置 |
| `api/group/list` | 通讯录 → 群聊；启动/手动刷新使用全量及增量同步 |
| `api/group/search` | 通讯录 → 添加朋友/群 → 群名称/群ID |
| `api/group/send_request` | 通讯录 → 群搜索结果 → 申请加入 |
| `api/group/request_list` | 群聊信息 → 入群申请 |
| `api/group/accept_request` | 群聊信息 → 入群申请 → 同意 |
| `api/group/reject_request` | 群聊信息 → 入群申请 → 拒绝 |
| `api/group/add_member` | 群聊信息 → 群成员 → 邀请好友 |
| `api/group/remove_member` | 群聊信息 → 群成员 → 移出 |
| `api/group/member_list` | 群聊信息 → 群成员，游标分页 |
| `api/group/member_detail` | 群聊信息 → 群成员 → 详情 |
| `api/group/self_detail` | 群聊信息中的本人角色、权限和群昵称 |
| `api/group/update_nickname` | 群聊信息 → 我的群昵称 → 修改 |
| `api/group/add_admin` | 群聊信息 → 群成员 → 设为管理员 |
| `api/group/remove_admin` | 群聊信息 → 群成员 → 移除管理员 |
| `api/group/transfer_ownership` | 群聊信息 → 群成员 → 转让群主 |
| `api/group/mute_member` | 群聊信息 → 群成员 → 禁言 |
| `api/group/unmute_member` | 群聊信息 → 群成员 → 解除禁言 |
| `api/group/mute_all` | 群聊信息 → 群资料 → 全员禁言 |
| `api/group/unmute_all` | 群聊信息 → 群资料 → 解除全员禁言 |
| `api/group/notice` | 群聊信息 → 群资料 → 群公告 |
| `api/group/update_notice` | 群聊信息 → 群公告 → 编辑 |
| `api/group/config` | 群聊信息 → 群设置及邀请权限展示 |
| `api/group/update_config` | 群聊信息 → 群设置 → 加群/邀请策略、搜索/历史开关、成员上限 |
| `api/group/leave` | 群聊信息 → 退出群聊（群主需先转让或解散） |
| `api/group/dissolve` | 群聊信息 → 解散群聊（群主） |

## 会话

| API | Chatly 功能入口 |
| --- | --- |
| `api/conversation/list` | 消息列表；Sync发现本页ID后按ID读取详情 |
| `api/conversation/sync` | 启动、重连和手动刷新时发现会话变化，配合按 ID 详情读取 |
| `api/conversation/pin` | 聊天右上角菜单 → 置顶会话 |
| `api/conversation/unpin` | 聊天右上角菜单 → 取消置顶 |
| `api/conversation/mute` | 聊天右上角菜单 → 消息免打扰 |
| `api/conversation/unmute` | 聊天右上角菜单 → 关闭免打扰 |
| `api/conversation/mark_unread` | 聊天右上角菜单 → 标记未读 |
| `api/conversation/unread_count` | 消息列表底部 → 未读总数（手动查询） |
| `api/conversation/clear` | 聊天右上角菜单 → 清空聊天记录（仅自己） |

## 消息

| API | Chatly 功能入口 |
| --- | --- |
| `api/msg/send` | 聊天输入框及图片/文件/音视频/富消息发送 |
| `api/msg/mark_read` | 前台展示收到的消息后自动合并上报已读水位 |
| `api/msg/recall` | 本人消息菜单 → 撤回 |
| `api/msg/update` | 本人文本消息菜单 → 编辑 |
| `api/msg/delete` | 消息菜单 → 仅为我删除 |
| `api/msg/pin` | 消息菜单 → 置顶消息 |
| `api/msg/unpin` | 消息菜单/置顶列表 → 取消置顶 |
| `api/msg/forward` | 消息菜单 → 转发 → 选择目标 |

## 消息记录

| API | Chatly 功能入口 |
| --- | --- |
| `api/history/list` | 打开聊天、加载更早记录、重连及定时校准；按SEQ和方向分页 |
| `api/history/pinned_list` | 聊天右上角菜单 → 置顶消息，分页显示 |
| `api/history/reader_list` | 消息菜单 → 查看已读成员，显示头像、昵称/备注和已读位置 |

## 附件

| API | Chatly 功能入口 |
| --- | --- |
| `api/oss/upload_file` | 聊天附件 → 文件、语音和视频上传 |
| `api/oss/upload_image` | 聊天图片选择、粘贴及拖放上传 |
| `api/oss/upload_avatar` | 个人设置 → 头像上传 |
| `api/oss/resolve` | 消息附件、图片和媒体资源地址解析 |

## 本次补齐与验证范围

消息菜单的发起群聊原来只跳转通讯录，现与通讯录群页共用创建表单，包含名称、简介、好友邀请；创建后更新群/会话列表并打开新会话。列表刷新失败不让已成功的创建重复提交。

未读总数增加独立手动查询与加载状态；服务端结果单独展示，不覆盖本地逐会话计数，不进入定时轮询、首屏或Sync热路径。

自动测试见 tests/create-group.test.ts（真实Shell和表单交互），其余能力的既有验证见 tests/readme.md。本表是实现入口对照，不代表每一项都已在真实浏览器中逐一提交；端到端验证范围应以实际运行结果为准。

建群响应为data.conversation及queued_member_count；最多10000个受邀好友通过MQ后台分批加入。新增辅助入口GET api/group/member_task_status（群主的群资料→查看成员任务进度），展示成功/待处理/失败人数和未加入UID，现已纳入本表的全部82项路由清单。

api/group/add_member同样最多10000个目标，返回task_id及queued_member_count；后台每批500人，失败后继续。member_task_status可按task_id查询本人任务，群主可查全群累计任务。
