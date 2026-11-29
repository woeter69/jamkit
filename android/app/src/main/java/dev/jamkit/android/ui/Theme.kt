package dev.jamkit.android.ui

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.*
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color

private val LightColors = lightColorScheme(
    primary = Color(0xFFC51936), onPrimary = Color.White,
    primaryContainer = Color(0xFFFFDADF), onPrimaryContainer = Color(0xFF3F0010),
    secondaryContainer = Color(0xFFFFDADF), onSecondaryContainer = Color(0xFF3F0010),
    background = Color(0xFFFFF8F7), onBackground = Color(0xFF201A1B),
    surface = Color(0xFFFFF8F7), onSurface = Color(0xFF201A1B),
    surfaceContainer = Color(0xFFF5EDEC), surfaceContainerHigh = Color(0xFFEFE7E6),
    onSurfaceVariant = Color(0xFF574346), outline = Color(0xFF8B7175),
)
private val DarkColors = darkColorScheme(
    primary = Color(0xFFFF8798), onPrimary = Color(0xFF65001C),
    primaryContainer = Color(0xFF8A1030), onPrimaryContainer = Color(0xFFFFDADF),
    secondaryContainer = Color(0xFF8A1030), onSecondaryContainer = Color(0xFFFFDADF),
    background = Color(0xFF1C1C1E), onBackground = Color(0xFFF2EDEE),
    surface = Color(0xFF1C1C1E), onSurface = Color(0xFFF2EDEE),
    surfaceContainer = Color(0xFF252527), surfaceContainerHigh = Color(0xFF303033),
    onSurfaceVariant = Color(0xFFDDC1C6), outline = Color(0xFFA68B90),
)
@Composable fun JamkitTheme(content: @Composable () -> Unit) {
    MaterialTheme(colorScheme = if (isSystemInDarkTheme()) DarkColors else LightColors, content = content)
}
