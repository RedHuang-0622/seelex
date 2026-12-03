# NOTICE — ONLYOFFICE Docs（AGPLv3）

`infra/office/compose.yaml` 拉取并运行 **ONLYOFFICE Docs Community Edition**（Document Server）。
本文件登记上游来源、许可与源码获取义务；它不构成法律意见。

## 上游与许可

| 项 | 内容 |
|---|---|
| 项目 | ONLYOFFICE Document Server（Community Edition） |
| 版权 | © Ascensio System SIA 及贡献者 |
| 许可 | GNU Affero General Public License v3.0（AGPL-3.0） |
| 许可全文 | <https://www.gnu.org/licenses/agpl-3.0.txt> |
| 上游仓库 | <https://github.com/ONLYOFFICE/DocumentServer> |
| 镜像 | `onlyoffice/documentserver`（Docker Hub 官方仓库） |

**版本以实际拉取为准，本文不做版本承诺。** `compose.yaml` 通过 `ONLYOFFICE_IMAGE_TAG`
选择 tag（默认 `latest`）；运行中的真实版本看 tag 与 digest：

```text
docker inspect --format '{{.Config.Image}} {{index .RepoDigests 0}}' seelex-office-documentserver
```

## 源码获取方式（AGPL §13）

AGPLv3 第 13 条：通过网络与本程序交互的用户，有权获得其对应源码（Corresponding Source）。
自托管**未修改**的官方镜像时，履约方式是给所运行 tag 的源码归档地址：

```text
# 把 <tag> 换成 docker inspect 得到的实际 tag
https://github.com/ONLYOFFICE/DocumentServer/tree/v<tag>
https://github.com/ONLYOFFICE/DocumentServer/archive/refs/tags/v<tag>.tar.gz
```

一旦对镜像或其内部脚本做了任何修改（自定义 Dockerfile、打补丁、裁剪组件、注入配置脚本），
镜像就不再是"未修改的上游制品"，必须把修改后的对应源码一并提供给网络用户。

## 镜像内的第三方组件

镜像内捆绑 PostgreSQL、RabbitMQ、nginx、Node.js 运行时、sdkjs / web-apps 前端、字体等，
各自适用其自身许可（含 Apache-2.0、MIT、BSD、SIL OFL 字体许可等）。这些组件的许可声明
以镜像内 `/usr/share/doc/*/copyright` 与上游构建脚本为准，本文不重复列举。
**对外分发镜像或对外提供服务前，应对镜像内容做一次许可清点。**

## 与 Seelex 自身许可的关系

Seelex 通过 HTTP API + iframe 与本服务交互，不链接、不包含、不修改其代码；本目录只交付
编排与脚本，不复制上游源码。**这是工程判断，不是法律结论**——对外分发或商业部署前，
AGPL 的边界（尤其"通过网络提供服务"是否触发 §13）需法务确认。
