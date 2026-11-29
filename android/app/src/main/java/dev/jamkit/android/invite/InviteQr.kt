package dev.jamkit.android.invite

import com.google.zxing.BarcodeFormat
import com.google.zxing.EncodeHintType
import com.google.zxing.qrcode.QRCodeWriter
import com.google.zxing.qrcode.decoder.ErrorCorrectionLevel
import dev.jamkit.network.InviteLink

/** Module grid includes the standard four-module quiet zone. No scaling or theme colors here. */
class InviteQr private constructor(val size: Int, private val modules: BooleanArray) {
    operator fun get(x: Int, y: Int) = modules[y * size + x]
    companion object {
        fun encode(link: InviteLink): InviteQr {
            val matrix = QRCodeWriter().encode(link.encode(), BarcodeFormat.QR_CODE, 0, 0,
                mapOf(EncodeHintType.MARGIN to 4, EncodeHintType.ERROR_CORRECTION to ErrorCorrectionLevel.M))
            return InviteQr(matrix.width, BooleanArray(matrix.width * matrix.height) { matrix[it % matrix.width, it / matrix.width] })
        }
    }
}
