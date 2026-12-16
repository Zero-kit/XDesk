---
name: "XDesk — Modern shadcn/ui Design System"
description: "Refined, minimal shadcn/ui (Radix UI + Tailwind CSS) design system for XDesk, a self-hosted remote desktop and low-latency FPS game streaming product with Desktop and Web clients."
---

## Overview

XDesk embodies a crisp, engineered, and distraction-free utility aesthetic inspired by **Vercel**, **Linear**, and **Raycast**. Built on modern **shadcn/ui** foundations, it prioritizes high-clarity information hierarchy, 1px hairline structure, and effortless scannability without gaming neon or decorative clutter.

The product spans two unified clients—a native **Desktop Client** (Controller + Host) and a pure-browser **Web Client** (Controller only)—that share an identical visual language, typography scale, and Light/Dark theme polarity. All primary management screens default to crisp Light Mode with full Light/Dark/System switching, while the full-screen in-stream HUD shifts to a high-contrast dark translucent frosted glass layer (`#0B0E16` at 85% opacity) that stays legible over fast-paced 3D FPS gameplay.

## Colors

The palette uses a monochrome **Zinc** neutral scale for surfaces, hairline borders, and primary actions, paired with **Emerald** (`#10B981`) exclusively for live online status indicators and **Red** for destructive disconnect/isolation states.

- **Primary (`#18181B` in light / `#FAFAFA` in dark):** High-contrast primary actions, active toggles, and primary headings.
- **Surfaces & Canvas:** Soft `zinc-50` (`#FAFAFA`) application canvas paired with pure white (`#FFFFFF`) cards and `1px` `zinc-200` (`#E4E4E7`) borders in Light Mode; deep `zinc-950` (`#09090B`) canvas and `zinc-900` (`#18181B`) cards with `zinc-800` (`#27272A`) borders in Dark Mode.
- **Secondary Text (`#71717A` in light / `#A1A1AA` in dark):** Subtle metadata, descriptions, and inactive labels.
- **Online & Semantic Accents:** `emerald-500` (`#10B981`) is reserved strictly for online status dots and active host service indicators.

```yaml
colors:
  online: "#10B981"
  emerald-surface: "#ECFDF5"
  emerald-text: "#047857"
  emerald-border: "#A7F3D0"
  hud-surface: "#0B0E16"
  hud-border: "#272A34"
  hud-text: "#F4F4F5"
  hud-muted: "#A1A1AA"
  hud-danger: "#F87171"
  hud-danger-bg: "#3B181C"
  error: "#DC2626"
  on-error: "#FFFFFF"
  light:
    primary: "#18181B"
    on-primary: "#FFFFFF"
    background: "#FAFAFA"
    on-background: "#18181B"
    surface: "#FFFFFF"
    on-surface: "#18181B"
    surface-subtle: "#F4F4F5"
    on-surface-subtle: "#52525B"
    secondary: "#F4F4F5"
    on-secondary: "#18181B"
    muted-text: "#71717A"
    border: "#E4E4E7"
    border-strong: "#D4D4D8"
  dark:
    primary: "#FAFAFA"
    on-primary: "#18181B"
    background: "#09090B"
    on-background: "#FAFAFA"
    surface: "#18181B"
    on-surface: "#FAFAFA"
    surface-subtle: "#27272A"
    on-surface-subtle: "#D4D4D8"
    secondary: "#27272A"
    on-secondary: "#FAFAFA"
    muted-text: "#A1A1AA"
    border: "#27272A"
    border-strong: "#3F3F46"
```

## Typography

XDesk pairs **Inter** (with `Noto Sans SC` / `PingFang SC` fallback for crisp Simplified Chinese rendering) for all UI headings, navigation, and controls, with **Fira Code** (`tabular-nums`) for monospace telemetry pills, latency figures, FPS caps, resolutions, and codec badges.

```yaml
typography:
  display-lg:
    fontFamily: "Inter"
    fontSize: 36px
    fontWeight: 600
    lineHeight: 44px
    letterSpacing: -0.5px
  display-lg-mobile:
    fontFamily: "Inter"
    fontSize: 28px
    fontWeight: 600
    lineHeight: 36px
    letterSpacing: -0.25px
  headline-lg:
    fontFamily: "Inter"
    fontSize: 24px
    fontWeight: 600
    lineHeight: 32px
    letterSpacing: -0.4px
  headline-md:
    fontFamily: "Inter"
    fontSize: 18px
    fontWeight: 600
    lineHeight: 26px
    letterSpacing: -0.2px
  title-md:
    fontFamily: "Inter"
    fontSize: 15px
    fontWeight: 600
    lineHeight: 22px
    letterSpacing: -0.1px
  body-md:
    fontFamily: "Inter"
    fontSize: 14px
    fontWeight: 400
    lineHeight: 21px
    letterSpacing: 0px
  body-sm:
    fontFamily: "Inter"
    fontSize: 13px
    fontWeight: 400
    lineHeight: 19px
    letterSpacing: 0px
  label-lg:
    fontFamily: "Inter"
    fontSize: 14px
    fontWeight: 500
    lineHeight: 20px
    letterSpacing: 0px
  label-md:
    fontFamily: "Inter"
    fontSize: 13px
    fontWeight: 500
    lineHeight: 18px
    letterSpacing: 0px
  label-sm:
    fontFamily: "Inter"
    fontSize: 12px
    fontWeight: 500
    lineHeight: 16px
    letterSpacing: 0px
  mono-md:
    fontFamily: "Fira Code"
    fontSize: 12px
    fontWeight: 500
    lineHeight: 16px
    letterSpacing: 0px
  mono-sm:
    fontFamily: "Fira Code"
    fontSize: 11px
    fontWeight: 500
    lineHeight: 15px
    letterSpacing: 0px
```

## Layout & Spacing

Desktop and Web management views use a fixed **220px left sidebar** paired with a fluid main workspace (`max-w-[1200px]` inner container) on a strict **4px / 8px** spacing grid. Every card grid uses CSS Grid (`grid-cols-1 md:grid-cols-3` for device cards; stacked single-column or clean multi-card sections for settings) with `16px` (`gutter-md`) or `24px` (`gutter-lg`) gaps.

```yaml
spacing:
  gutter-xs: 4px
  gutter-sm: 8px
  gutter-md: 16px
  gutter-lg: 24px
  gutter-xl: 32px
  section: 40px
  page-margin: 24px
```

## Elevation & Depth

Primary management screens rely on **1px hairline borders** (`light-border` / `dark-border`) and crisp surface contrast (`zinc-50` canvas beneath `#FFFFFF` cards) rather than heavy drop shadows. Subtle shadows are reserved exclusively for floating popovers, segmented control active pills, and the in-stream frosted-glass HUD (`backdrop-blur-md`).

## Shapes

Modern shadcn/ui geometry: crisp, restrained corner radii that nest cleanly (`outer - padding = inner`).

```yaml
rounded:
  sm: 6px
  DEFAULT: 8px
  md: 10px
  lg: 12px
  xl: 16px
  full: 9999px
```

## Motion & Micro-interaction

Interactions feel immediate and mechanical—hover states, segmented control switches, and toggles settle in `120ms` with `ease-out`, while expandable HUD panels transition smoothly in `180ms`. No decorative looping animations; status dots remain static or subtly crisp.

```yaml
motion:
  state-change:
    duration: 120ms
    delay: 0ms
    timingFunction: ease-out
  surface-enter:
    duration: 180ms
    delay: 0ms
    timingFunction: cubic-bezier(0.2, 0, 0, 1)
```

## Voice & Content Strategy

All UI copy is written in concise, idiomatic **Simplified Chinese (简体中文)** with technical precision:
- **Tone:** Direct, calm, and engineering-focused. Avoid marketing fluff or gaming slang.
- **Action Labels:** Use clear verb phrases (`连接`, `网络唤醒`, `登录`, `同步剪贴板`, `断开连接`).
- **Telemetry & Specs:** Always pair monospace `tabular-nums` with exact units (`11ms`, `144 Hz`, `120 FPS`, `14.2 Mbps`, `2560×1440`, `H.265`).

## Components

Component implementations live as individual HTML sticker sheet files in
`components/`. Each file contains the canonical, styled HTML components with
`<!-- COMPONENT: name -->` comment markers. Read each file before use.

- **Badge** → `@components/badge.html` — `badge-numeric`, `badge-dot`
- **Button** → `@components/button.html` — `button-primary`, `button-icon`, `button-with-icon`
- **Card** → `@components/card.html` — `card-elevated`, `card-action`, `card-interactive`, `card-interactive-2`
- **Input Field** → `@components/input-field.html` — `input-field-text`, `input-field-icon`
- **Tabs** → `@components/tabs.html` — `tabs-horizontal`, `tabs-with-icon`
- **Toggle** → `@components/toggle.html` — `toggle-standard`, `toggle-label`, `toggle-description`
