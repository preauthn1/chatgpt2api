# 前端第三方依赖（本地固定版本）

这些文件原本从 jsDelivr 运行时加载，现改为随仓库发布，避免 CDN 或网络路径被篡改后在管理员浏览器执行任意代码（审计 E-03）。

| 文件 | 来源 |
| --- | --- |
| daisyui.css | daisyui@5.8.0/daisyui.css |
| alpinejs.js | alpinejs@3.17.5/dist/module.esm.js |
| dayjs.js | dayjs@1.11.23 (+esm) |
| chart.js | chart.js@4.6.1/auto (+esm) |
| npm_@kurkle_color@0.3.4.js | @kurkle/color@0.3.4 (+esm，chart.js 依赖) |
| marked.js | marked@18.2.0 (+esm) |
| dompurify.js | dompurify@3.4.18 (+esm) |
| eventsource-parser-stream.js | eventsource-parser@4.1.3/stream (+esm) |

升级时重新下载对应版本，并把 `/npm/...` 绝对导入改写成 `./` 相对导入，SHA-256 写入 SHA256SUMS。
