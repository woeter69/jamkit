package dev.jamkit.android.invite

import com.google.zxing.*
import com.google.zxing.common.HybridBinarizer
import dev.jamkit.network.*
import org.junit.Assert.*
import org.junit.Test

class InvitationTest {
    @Test fun qrDecodesToExactInviteIncludingIpv6AndLongCode() {
        for (host in listOf("localhost", "::1", "a".repeat(63) + "." + "b".repeat(63) + "." + "c".repeat(63) + "." + "d".repeat(61))) {
            val link = InviteLink.create(ServerEndpoint(host, 7443), "a".repeat(128))
            val qr = InviteQr.encode(link)
            val scale = 6; val size = qr.size * scale
            val pixels = IntArray(size * size) { if (qr[it % size / scale, it / size / scale]) 0xFF000000.toInt() else 0xFFFFFFFF.toInt() }
            val decoded = MultiFormatReader().decode(BinaryBitmap(HybridBinarizer(RGBLuminanceSource(size, size, pixels))))
            assertEquals(link.encode(), decoded.text)
            assertEquals(host, InviteLink.parse(decoded.text)!!.endpoint.host)
        }
    }
    @Test fun qrHasFourModuleWhiteQuietZoneOnAllSides() {
        val qr = InviteQr.encode(InviteLink.create(ServerEndpoint("localhost", 7443), "code"))
        for (i in 0 until qr.size) for (margin in 0..3) {
            assertFalse(qr[i, margin]); assertFalse(qr[margin, i])
            assertFalse(qr[i, qr.size - 1 - margin]); assertFalse(qr[qr.size - 1 - margin, i])
        }
    }
    @Test fun inboxKeepsOnlyLatestAndOlderDismissCannotEraseNewInvitation() {
        val inbox = InvitationInbox()
        inbox.receive("jamkit://join/first?host=localhost&port=7443")
        val first = inbox.state.value!!
        inbox.receive("jamkit://join/second?host=localhost&port=7443")
        val second = inbox.state.value!!
        assertNotEquals(first.id, second.id)
        inbox.dismiss(first.id); assertEquals(second, inbox.state.value)
        inbox.dismiss(second.id); assertNull(inbox.state.value)
    }
    @Test fun malformedInputBecomesActionableInvalidStateWithoutEchoingInput() {
        val inbox = InvitationInbox()
        inbox.receive("https://untrusted.invalid/?token=do-not-echo")
        assertNull(inbox.state.value!!.link)
        assertFalse(inbox.state.value.toString().contains("do-not-echo"))
    }
}
