import type { Component } from 'vue'
import {
  Brain,
  MessagesSquare,
  NotebookPen,
  Settings,
  UserRound,
  Users,
  Bot,
  LayoutDashboard,
  Wrench,
  MessageCircle,
  Send,
  Gamepad2,
  KeyRound,
  BookOpen,
  ShieldCheck,
  Sprout,
  Images,
  CalendarClock,
  Mail,
  Plug,
  Sun,
} from 'lucide-vue-next'

export interface NavLeaf { to: string; label: string; icon: Component }
export interface NavGroup { label: string; items: NavLeaf[] }

/**
 * 四个入口按「你来这里想做什么」划分，而不是按功能来自哪个模块。
 * 低频管理项下沉，不再与她的生活平起平坐；未接通的能力不应出现在这里。
 */
export const NAV_GROUPS: NavGroup[] = [
  { label: '今天', items: [
    { to: '/today', label: '今天', icon: Sun },
    { to: '/chat', label: '对话', icon: MessagesSquare },
  ] },
  { label: '关于她', items: [
    { to: '/her/character', label: '她是谁', icon: UserRound },
    { to: '/memory', label: '记忆', icon: Brain },
    { to: '/her/diary', label: '日记', icon: NotebookPen },
    { to: '/her/whispers', label: '碎碎念', icon: MessageCircle },
    { to: '/her/growth', label: '成长', icon: Sprout },
    { to: '/her/album', label: '相册', icon: Images },
    { to: '/workbench', label: '工作台', icon: Wrench },
    { to: '/her/worldbook', label: '世界书', icon: BookOpen },
    { to: '/her/rules', label: '铁律', icon: ShieldCheck },
    { to: '/proactive', label: '主动与预约', icon: CalendarClock },
  ] },
  { label: '连接', items: [
    { to: '/contacts', label: '联系人', icon: Users },
    { to: '/channels/wechat', label: '微信', icon: MessageCircle },
    { to: '/channels/feishu', label: '飞书', icon: Send },
    { to: '/channels/telegram', label: 'Telegram', icon: Send },
    { to: '/channels/discord', label: 'Discord', icon: Gamepad2 },
    { to: '/channels/slack', label: 'Slack', icon: MessagesSquare },
    { to: '/channels/qq', label: 'QQ', icon: Bot },
    { to: '/channels/email', label: '邮箱', icon: Mail },
    { to: '/accounts', label: '她自己的账号', icon: KeyRound },
  ] },
  { label: '设置', items: [
    { to: '/system/settings', label: '设置', icon: Settings },
    { to: '/system/overview', label: '概览', icon: LayoutDashboard },
    { to: '/system/plugins', label: '扩展', icon: Plug },
    { to: '/system/mcp', label: 'MCP', icon: Plug },
  ] },
]
