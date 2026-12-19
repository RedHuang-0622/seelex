# 柱线混合图规范（Combo Chart）

> 工具：Mermaid `xychart-beta` · `scripts/render_diagram.mjs`

---

## 适用场景

- 同一时间轴上的**量级 + 趋势**双信息：柱表示绝对量（营收、访问量），线表示比率或均值（增长率、转化率）。
- 计划值（柱）与完成值（线）对比。
- 多系列离散对比中，突出其中一个系列的走势。

不适用：

- 需要两条**独立 Y 轴**（左轴营收、右轴百分比）——Mermaid `xychart-beta` 只有一个 Y 轴，应拆成上下两个 panel，或改用表格 + 折线。
- 纯占比构成 → 饼图 / 矩形树图；纯趋势 → 折线图。

---

## Mermaid 模板

```mermaid
xychart-beta
    title "季度营收与完成率"
    x-axis ["Q1", "Q2", "Q3", "Q4"]
    y-axis "营收（万元）" 0 --> 600
    bar [320, 380, 410, 470]
    line [312, 365, 402, 455]
```

量级差异过大时，先**归一化到同一量纲**再画（例如都换算成指数或百分比），不要在一根轴上硬塞两种单位：

```mermaid
xychart-beta
    title "月度访问与转化率（指数化）"
    x-axis ["1月", "2月", "3月", "4月", "5月", "6月"]
    y-axis "指数（基准=100）" 0 --> 200
    bar [100, 108, 121, 134, 150, 163]
    line [100, 104, 112, 118, 126, 131]
```

---

## 布局与配色

1. 柱在前、线在后声明，Mermaid 按声明顺序绘制，线会压住柱顶。
2. 柱数量控制在 **6–12** 个；超过 12 个改折线图。
3. 柱与线使用同一色系的深浅两级（例如柱 `#3B82F6` 半透明、线 `#1E40AF`），不要用两个高饱和对撞色。
4. 标题写清单位；Y 轴标签必须带量纲，避免“营收”与“营收（万元）”混用。
5. 需要自定义主题时在文件头加 init 指令：

```mermaid
%%{init: {'theme':'base','themeVariables':{
  'fontFamily':'PingFang SC, Inter, sans-serif',
  'xyChart':{'backgroundColor':'#FFFFFF','titleColor':'#0F172A','xAxisLabelColor':'#475569','yAxisLabelColor':'#475569','plotColorPalette':'#3B82F6,#1E40AF'}
}}}%%
xychart-beta
    title "季度营收与完成率"
    x-axis ["Q1", "Q2", "Q3", "Q4"]
    y-axis "营收（万元）" 0 --> 600
    bar [320, 380, 410, 470]
    line [312, 365, 402, 455]
```

---

## 常见坑

| 坑 | 现象 | 处理 |
|---|---|---|
| 双单位硬塞一根轴 | 线被压成贴底直线 | 归一化或拆 panel |
| 柱、线颜色相同 | 读者分不清量级与趋势 | 同色系深浅两级 |
| 类目标签过长 | X 轴文字重叠 | 缩写 + 图注解释，或改横向条形图 |
| 数据点过多 | 柱宽小于 4px，视觉噪声 | 聚合到季度/月，或换折线图 |
| `x-axis` 写成无引号中文 | 部分版本解析失败 | 类目统一加双引号 |
| 在 `y-axis` 里写百分比与数值混排 | 轴刻度语义错乱 | 只保留一种量纲，比率放标题或图注 |

---

## 生成方式

```bash
# 写入 flow.mmd 后渲染（输出格式由 --output 扩展名决定）
node scripts/render_diagram.mjs --input combo.mmd --output combo.svg
node scripts/render_diagram.mjs --input combo.mmd --format png --width 1600
```

`xychart-beta` 在 Mermaid 10.9+ 可用；mermaid-cli 会随 `npx -y @mermaid-js/mermaid-cli` 拉取当前版本，若企业内网锁定了旧版 mermaid，先用 `--help` 中的全局安装方式升级。
