# Android interface

Authority: [native client definition](../docs/clients.md) and [product definition](../docs/product.md). This extends those commitments; it does not replace the product identity.

Mode: Operate. A listener should find and play original demo audio immediately. The initial build opens Listen, with Library and Jam as native destinations. Local playback is labeled as local, and unavailable room/provider actions explain their state.

The Material 3 type scale uses the system font. Light surfaces are warm neutral, dark surfaces preserve `#1C1C1E` and `#252527`. Primary roles use `#C51936` on light backgrounds and `#FF8798` on dark backgrounds to retain contrast; the documented red identity remains in the related family. Colors live in `ui/Theme.kt`, not in individual controls. Decorative cover art uses original geometric wave motifs with bounded palettes and makes no diagnostic or audio-data claim.

Compact widths use bottom navigation. At 600 dp the shell uses a navigation rail. Content has readable maximum widths, scrolls vertically, respects safe/system insets, and uses native 48 dp or larger touch targets. Art is decorative; controls have action labels. No custom navigation gestures or global animation overrides are added. Disabled room actions have adjacent explanations.

Visual sign-off requires rendered emulator/device captures, light/dark and increased font scale, phone and expanded widths, plus checking reachable loading/error/empty/playback states. Compilation or a Compose preview alone does not establish that sign-off.
