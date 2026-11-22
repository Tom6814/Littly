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
  BookOpen, ShieldCheck, Sprout, Images, CalendarClock, Mail, Plug,
} from 'lucide-vue-next'

export interface NavLeaf { to: string; label: string; icon: Component }
export interface NavGroup { label: string; items: NavLeaf[] }

export const NAV_GROUPS: NavGroup[] = [
  { label: '今天', items: [{ to: '/chat', label: '对话', icon: MessagesSquare }] },
  { label: '她', items: [
    { to: '/her/character', label: '角色卡', icon: UserRound },
    { to: '/her/diary', label: '日记', icon: NotebookPen },
    { to: '/her/whispers', label: '碎碎念', icon: MessageCircle },
    { to: '/her/worldbook', label: '世界书', icon: BookOpen },
    { to: '/her/rules', label: '铁律', icon: ShieldCheck },
    { to: '/her/growth', label: '成长', icon: Sprout },
    { to: '/her/album', label: '相册', icon: Images },
    { to: '/proactive', label: '主动与预约', icon: CalendarClock },
    { to: '/workbench', label: '工作台', icon: Wrench },
  ] },
  { label: '记忆', items: [{ to: '/memory', label: '记忆', icon: Brain }] },
  { label: '世界', items: [
    { to: '/contacts', label: '联系人', icon: Users },
    { to: '/accounts', label: '账号', icon: KeyRound },
    { to: '/channels/wechat', label: '微信', icon: MessageCircle },
    { to: '/channels/feishu', label: '飞书', icon: Send },
    { to: '/channels/telegram', label: 'Telegram', icon: Send },
    { to: '/channels/discord', label: 'Discord', icon: Gamepad2 },
    { to: '/channels/slack', label: 'Slack', icon: MessagesSquare },
    { to: '/channels/qq', label: 'QQ', icon: Bot },
    { to: '/channels/email', label: '邮箱', icon: Mail },
  ] },
  { label: '系统', items: [
    { to: '/system/overview', label: '概览', icon: LayoutDashboard },
    { to: '/system/settings', label: '设置', icon: Settings },
    { to: '/system/mcp', label: 'MCP', icon: Plug },
  ] },
]
