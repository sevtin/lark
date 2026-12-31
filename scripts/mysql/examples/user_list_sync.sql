-- 设计约定：业务数据正确性由程序校验和事务保证；不使用、不得新增 CONSTRAINT ... CHECK 约束。
-- 主键、唯一索引、NOT NULL和既有外键继续保留；枚举、范围、状态关联及SEQ边界由写入程序负责。
-- 用户列表同步SQL片段，须由服务校验参数、权限及分支结果，不是可直接部署的接口实现。
-- 好友直接同步friend行（含删除墓碑）；群列表直接同步user_conversation.group_ver（含群列表删除墓碑）。
-- 以下所有读写使用同一权威主库；接口响应在事务提交后返回。
USE `chat`;

-- BEGIN FRIEND_UPSERT
-- 输入：@uid、@friend_uid、@state_id、@relation_id、@remark、@now_ts。
-- 接受申请/恢复关系/修改备注的单向示例；纯备注修改须先在锁内检查有效好友，不能恢复已删除关系。
-- 重复业务请求先在锁内检查是否已生效；无有效变化不分配版本；资料刷新可主动分配新版本。
-- 私聊存在时先锁conversation，再按UID升序锁双方state；所有私聊创建/备注入口采用相同锁顺序。
-- friend.remark变更须同事务更新私聊user_conversation.remark，不改变对方备注或群备注。
START TRANSACTION;
SET @private_conv=0;
SELECT conv_id INTO @private_conv FROM conversation
WHERE private_uid_low=LEAST(@uid,@friend_uid) AND private_uid_high=GREATEST(@uid,@friend_uid)
  AND conv_type=1 FOR UPDATE;
INSERT INTO user_list_state (state_id,uid,list_type,created_ts,updated_ts)
VALUES (@state_id,@uid,1,@now_ts,@now_ts)
ON DUPLICATE KEY UPDATE state_id=user_list_state.state_id;
SELECT ver INTO @old_ver FROM user_list_state
WHERE uid=@uid AND list_type=1 FOR UPDATE;
UPDATE user_list_state SET ver=ver+1,updated_ts=@now_ts
WHERE uid=@uid AND list_type=1;
INSERT INTO friend (relation_id,uid,friend_uid,conv_id,remark,ver,created_ts,updated_ts)
VALUES (@relation_id,@uid,@friend_uid,@private_conv,@remark,@old_ver+1,@now_ts,@now_ts)
ON DUPLICATE KEY UPDATE conv_id=@private_conv,remark=@remark,ver=@old_ver+1,updated_ts=@now_ts,deleted_ts=0;
UPDATE user_conversation SET remark=@remark,state_ver=state_ver+1,updated_ts=@now_ts
WHERE uid=@uid AND conv_id=@private_conv AND BINARY remark<>BINARY @remark;
COMMIT;
-- END FRIEND_UPSERT

-- BEGIN PRIVATE_REMARK_INIT
-- 私聊创建/个人行补建事务的一部分：已锁定规范化conversation及本用户user_list_state(uid,1)。
-- 调用方先校验@conv_id为该用户与@friend_uid的唯一私聊，已创建user_conversation；
-- 好友不存在（含收藏消息）时空备注；已有软删除好友仍保留本人的备注。
SELECT ver INTO @old_ver FROM user_list_state WHERE uid=@uid AND list_type=1 FOR UPDATE;
UPDATE friend SET conv_id=@conv_id,ver=@old_ver+1,updated_ts=@now_ts
WHERE uid=@uid AND friend_uid=@friend_uid AND conv_id<>@conv_id;
SET @bound=ROW_COUNT();
UPDATE user_list_state SET ver=ver+1,updated_ts=@now_ts
WHERE uid=@uid AND list_type=1 AND @bound=1;
UPDATE user_conversation uc
LEFT JOIN friend f ON f.uid=uc.uid AND f.friend_uid=@friend_uid
SET uc.state_ver=uc.state_ver+1,uc.updated_ts=@now_ts,uc.remark=COALESCE(f.remark,'')
WHERE uc.uid=@uid AND uc.conv_id=@conv_id AND BINARY uc.remark<>BINARY COALESCE(f.remark,'');
-- 对方个人行按相同规则初始化；不存在好友时不创建关系、不增加好友水位。
-- END PRIVATE_REMARK_INIT

-- BEGIN FRIEND_DELETE
-- 输入：@uid、@friend_uid、@now_ts；now_ts必须为正数。双向删除须在同一事务处理双方。
START TRANSACTION;
SELECT ver INTO @old_ver FROM user_list_state
WHERE uid=@uid AND list_type=1 FOR UPDATE;
-- 应用必须检查state存在；否则ROLLBACK，不能复用连接中残留的变量。
UPDATE friend SET deleted_ts=@now_ts,updated_ts=@now_ts,ver=@old_ver+1
WHERE uid=@uid AND friend_uid=@friend_uid AND deleted_ts=0;
SET @changed = ROW_COUNT();
UPDATE user_list_state SET ver=ver+1,updated_ts=@now_ts
WHERE uid=@uid AND list_type=1 AND @changed=1;
COMMIT;
-- END FRIEND_DELETE

-- BEGIN FRIEND_DELTA_PAGE
-- 输入：@uid、@state_id、@after、@until；第一页until取本快照state.ver，后续页固定。
-- 应用必须先检查state存在、state_id/epoch匹配及floor_ver<=after<=until<=ver，否则回滚。
SET TRANSACTION ISOLATION LEVEL REPEATABLE READ;
START TRANSACTION WITH CONSISTENT SNAPSHOT;
SELECT state_id,ver,floor_ver FROM user_list_state
WHERE uid=@uid AND list_type=1;
SELECT friend_uid,remark,source,ver,
       CASE WHEN deleted_ts=0 THEN 'upsert' ELSE 'delete' END AS op
FROM friend
WHERE uid=@uid AND ver>@after AND ver<=@until
ORDER BY ver,friend_uid LIMIT 101;
-- 不加deleted_ts=0，删除行本身就是通知。客户端按friend_uid保存ver，删除也保留版本标记。
-- 每个对象独立分配版本：有探测项时只消费前100条，next取第100条ver，否则next=until。
-- 某行在分页间被更新到until之后时留到下一轮读取；这是最终状态收敛，不是历史快照重放。
COMMIT;
-- END FRIEND_DELTA_PAGE

-- BEGIN DELTA_PAGE
-- 群列表；输入：@uid、@state_id、@after、@until。
-- 第一页until取本快照state.ver，后续页固定；应用检查state存在、代次及floor_ver<=after<=until<=ver。
SET TRANSACTION ISOLATION LEVEL REPEATABLE READ;
START TRANSACTION WITH CONSISTENT SNAPSHOT;
SELECT state_id,ver,floor_ver FROM user_list_state
WHERE uid=@uid AND list_type=2;
SELECT conv_id,role,group_ver,
       CASE WHEN removed_ts=0 THEN 'upsert' ELSE 'delete' END AS op
FROM user_conversation
WHERE uid=@uid AND conv_type=2 AND group_ver>@after AND group_ver<=@until
ORDER BY group_ver,conv_id LIMIT 101;
-- 不过滤墓碑、不关联共享表；每对象独立分配版本，客户端按conv_id保存group_ver（删除也保留）。
-- 有探测项只消费前100条，next取第100条group_ver，否则next=until；行移到until之后留待下一轮。
-- 名称/头像按本页有效conv_id单独批量读取；公共资料不参与关系版本合并。
COMMIT;
-- END DELTA_PAGE

-- BEGIN GROUP_LIST_UPDATE
-- 群列表投影更新片段；输入：@uid、@conv_id、@role、@removed_ts、@now_ts。
-- 这是关系写事务的一部分，不是完整入退群接口：调用方开启事务，先锁群及全部相关state，
-- 校验业务状态并写conversation_member/member_count/member_ver、创建user_conversation后执行本片段，再提交。
-- 应用先检查state及个人行存在；重复请求无变化不分配版本；每个变更对象独立调用。
SELECT ver INTO @old_ver FROM user_list_state
WHERE uid=@uid AND list_type=2 FOR UPDATE;
UPDATE user_list_state SET ver=ver+1,updated_ts=@now_ts
WHERE uid=@uid AND list_type=2;
UPDATE user_conversation
SET conv_type=2,role=@role,group_ver=@old_ver+1,removed_ts=@removed_ts
WHERE uid=@uid AND conv_id=@conv_id;
-- 入群/重新加入removed_ts=0；退出/移除/封禁及群关闭/解散置正数；member_status由关系写操作同步。
-- 隐藏会话等个人操作不改group_ver/removed_ts；恢复关闭群时重新检查成员资格。
-- END GROUP_LIST_UPDATE

-- BEGIN FRIEND_FULL_PAGE
-- 首次在同一快照捕获state.ver为baseline，及有效好友MAX(friend_uid)为max_object。
-- 全量每页及追赶增量前检查baseline>=floor_ver，固定max_object；全量后从baseline追赶。
SELECT relation_id,friend_uid,remark,source,ver FROM friend
WHERE uid=@uid AND deleted_ts=0 AND friend_uid>@after_object AND friend_uid<=@max_object
ORDER BY friend_uid LIMIT 101;
-- END FRIEND_FULL_PAGE

-- BEGIN GROUP_FULL_PAGE
-- 用户群列表与会话隐藏无关；输入：@uid、@after_object、@max_object。
SELECT conv_id,role,group_ver FROM user_conversation
WHERE uid=@uid AND conv_type=2 AND removed_ts=0
  AND conv_id>@after_object AND conv_id<=@max_object
ORDER BY conv_id LIMIT 101;
-- END GROUP_FULL_PAGE

-- BEGIN FRIEND_TOMBSTONE_CLEANUP
-- 输入：@uid、@cutoff、@now_ts；只清理ver<=cutoff的墓碑，不能删除有效好友。
START TRANSACTION;
SELECT ver,floor_ver FROM user_list_state
WHERE uid=@uid AND list_type=1 FOR UPDATE;
-- 应用检查state存在、floor_ver<=cutoff<=ver及保留期/批次限制，否则ROLLBACK。
-- 先清空待物理移除好友的私聊备注投影，保留群备注及其他个人设置。
UPDATE user_conversation uc
JOIN conversation c ON c.conv_id=uc.conv_id AND c.conv_type=1
JOIN friend f ON f.uid=uc.uid
 AND f.friend_uid=IF(uc.uid=c.private_uid_low,c.private_uid_high,c.private_uid_low)
SET uc.remark='',uc.state_ver=uc.state_ver+1,uc.updated_ts=@now_ts
WHERE f.uid=@uid AND f.ver<=@cutoff AND f.deleted_ts<>0 AND uc.remark<>''
  AND uc.uid IN (c.private_uid_low,c.private_uid_high);
DELETE FROM friend WHERE uid=@uid AND ver<=@cutoff AND deleted_ts<>0;
UPDATE user_list_state SET floor_ver=@cutoff,updated_ts=@now_ts
WHERE uid=@uid AND list_type=1;
-- 清理和水位一起提交；cursor<floor要求重新全量，cursor=floor仍有效。
COMMIT;
-- END FRIEND_TOMBSTONE_CLEANUP

-- BEGIN LOG_CLEANUP
-- 群列表墓碑清理；沿用旧片段名。不能物理删除个人行（仍有会话设置/历史）。
START TRANSACTION;
SELECT ver,floor_ver FROM user_list_state
WHERE uid=@uid AND list_type=2 FOR UPDATE;
-- 应用检查state存在、floor_ver<=cutoff<=ver及保留期/批次限制，否则ROLLBACK。
UPDATE user_conversation SET group_ver=0
WHERE uid=@uid AND conv_type=2 AND removed_ts<>0 AND group_ver<=@cutoff;
UPDATE user_list_state SET floor_ver=@cutoff,updated_ts=@now_ts
WHERE uid=@uid AND list_type=2;
-- 保留removed_ts和个人设置；重入群使用新版本恢复原行。
COMMIT;
-- END LOG_CLEANUP
