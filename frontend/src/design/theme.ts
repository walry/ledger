import { theme } from 'ant-design-vue'
import type { ThemeConfig } from 'ant-design-vue/es/config-provider/context'

/**
 * Ant Design 主题令牌。
 *
 * 与 `src/design/tokens.css` 保持一致：改品牌色/圆角/字体时两处同步更新。
 * 自定义样式请使用 tokens.css 的 CSS 变量，不要直接写十六进制色值。
 */
export const fontSans =
  "-apple-system, BlinkMacSystemFont, 'Segoe UI', 'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', 'Helvetica Neue', Arial, sans-serif"

export const themeConfig: ThemeConfig = {
  algorithm: theme.defaultAlgorithm,
  token: {
    // 品牌与语义色
    colorPrimary: '#1677ff',
    colorInfo: '#1677ff',
    colorSuccess: '#16a34a',
    colorWarning: '#d97706',
    colorError: '#dc2626',
    colorLink: '#1677ff',

    // 文本
    colorTextBase: '#0f172a',
    colorText: 'rgba(15, 23, 42, 0.92)',
    colorTextSecondary: 'rgba(15, 23, 42, 0.65)',
    colorTextTertiary: 'rgba(15, 23, 42, 0.45)',

    // 背景与描边
    colorBgBase: '#ffffff',
    colorBgLayout: '#f5f7fa',
    colorBgContainer: '#ffffff',
    colorBorder: '#e5e7eb',
    colorBorderSecondary: '#f0f2f5',

    // 形状与排版
    borderRadius: 8,
    borderRadiusLG: 12,
    controlHeight: 32,
    fontFamily: fontSans,
    fontSize: 14,
    fontWeightStrong: 600,

    // 阴影
    boxShadowSecondary: '0 8px 24px rgba(15, 23, 42, 0.12)',
  },
  components: {
    Layout: {
      colorBgBody: '#f5f7fa',
    },
  },
}
