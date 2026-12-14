# Twitter/X 媒体归档技能

入口为 [SKILL.md](SKILL.md)，参数与恢复说明见 [references/operations.md](references/operations.md)。

常用流程：

~~~powershell
python -m pip install -r requirements.txt
python scripts/batch_archiver.py --stage --target "博主名"
# 用户在待审目录筛选后：
python scripts/push_staged.py
~~~

默认先暂存，不改正式库。入库只写电脑库，失败可重跑原命令。角色正则只提供命名建议，经确认的命名可通过 --names 提交。

旧图整合保留字节不同的原件，不根据相似哈希断定作者删图。手机同步与反向同步已移除。

~~~powershell
python -m unittest discover -s tests -v
python scripts/package_skill.py
~~~

分发包使用白名单，不包含凭据、私人注册表或历史任务文件。现有个人配置与历史文件保留在原目录。
