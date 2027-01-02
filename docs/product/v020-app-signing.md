# FractalMind App：签名与 hardened runtime

对应 [#60](https://github.com/fractalmind-labs/fractalmind-os/issues/60)。签名解决两件事：

- **钥匙串授权。** macOS 按签名判断“是不是同一个程序”。临时签名每次构建都变，每次重装都会再弹钥匙串授权。Developer ID 签名带 Team ID，同一身份签的新版本沿用原来的授权。
- **内存读取。** 没有 hardened runtime 时，同一用户下的其他进程可以附加调试器，读到已解锁的设备密钥。

## 现在的状态

| 项目 | 状态 |
| --- | --- |
| hardened runtime | 已在 `tauri.macos.conf.json` 开启，权限声明为空（`Entitlements.plist`）。CI 每次都用临时签名打包并检查。 |
| Developer ID 签名与公证 | 流程已写好，**缺证书，从未运行过**。 |
| Windows 代码签名 | 未配置。仓库里还缺 `icons/icon.ico`，桌面壳目前在 Windows 上无法构建。 |
| Android 发布签名 | 未配置。CI 只出调试签名的 APK，不能用来发布。 |

权限声明保持为空。尤其不能加 `com.apple.security.get-task-allow`，它等于重新允许调试器附加。确实需要新增时，同时修改 `scripts/verify-macos-signature.mjs` 并说明原因，否则检查会失败。

没有声明 keychain access group。App 用的是登录钥匙串，访问控制看签名身份，不需要这个声明；而声明它需要 provisioning profile，缺了会无法启动。等 [#61](https://github.com/fractalmind-labs/fractalmind-os/issues/61) 改用 Secure Enclave 时再一起加入。

## 准备一次签名构建

需要 Apple Developer Program 账号。由账号持有人完成：

1. 创建 “Developer ID Application” 证书，连同私钥导出为 `.p12`。
2. 在 App Store Connect 创建一把用于公证的 API key，下载 `.p8`。
3. 在仓库设置里新建 environment `fractalmind-app-release`，只允许 `main` 分支，并设置需要审核的人。
4. 在这个 environment 里填入：

| 名称 | 类型 | 内容 |
| --- | --- | --- |
| `APPLE_CERTIFICATE` | secret | `.p12` 的 base64（`openssl base64 -A -in cert.p12`） |
| `APPLE_CERTIFICATE_PASSWORD` | secret | 导出 `.p12` 时设的密码 |
| `APPLE_SIGNING_IDENTITY` | variable | `Developer ID Application: 名称 (TEAMID)` |
| `APPLE_API_ISSUER` | secret | API key 的 Issuer ID |
| `APPLE_API_KEY` | secret | API key 的 Key ID |
| `APPLE_API_KEY_P8` | secret | `.p8` 文件内容 |

然后在 `main` 上手动运行 “FractalMind App: Signed macOS build”。它只产出 workflow artifact，不发布。

在自己的 Mac 上签名时，把证书装进登录钥匙串，再执行：

```sh
export APPLE_SIGNING_IDENTITY="Developer ID Application: 名称 (TEAMID)"
./node_modules/.bin/tauri build --bundles app --config '{"bundle":{"active":true}}'
node scripts/verify-macos-signature.mjs src-tauri/target/release/bundle/macos/FractalMind.app
```

加上 `--release` 会再检查 Team ID、时间戳、公证和 Gatekeeper。

## 第一次换成固定签名时

之前由临时签名版本写入的钥匙串条目，新签名第一次读取时会弹一次授权，之后不再出现。自带的 `fractalmind-envd` 也会换成同一身份签名，已接入的主机在第一次升级时要有人在场点一次允许，否则无人值守的主机会停在那里。

## 还需要在真机上确认

- 同一身份重新打包后，读取已有密钥不再弹窗。
- 对发布构建附加调试器被系统拒绝。
- 公证通过，下载后 Gatekeeper 正常放行。
