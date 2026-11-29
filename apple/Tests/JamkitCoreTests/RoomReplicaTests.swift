import JamkitCore
import JamkitProtocol
import SwiftProtobuf
import XCTest

typealias Event = Appljamkit_V1_ServerEvent
typealias Playback = Appljamkit_V1_PlaybackState

func playback(generation: UInt64 = 2) -> Playback {
    var value = Playback()
    value.clockID = "clock"
    value.roomSessionID = "session"
    value.status = .idle
    value.generation = generation
    return value
}

func envelope(sequence: UInt64 = 0, version: UInt64 = 3) -> Event {
    var value = Event()
    value.clockID = "clock"
    value.roomSessionID = "session"
    value.serverElapsedNanos = 100
    value.sequence = sequence
    value.stateVersion = version
    return value
}

func snapshot(sequence: UInt64 = 4, version: UInt64 = 3) -> Event {
    var room = Appljamkit_V1_RoomState()
    room.roomID = "room"
    room.hostID = "host"
    room.participantIds = ["host"]
    room.clockID = "clock"
    room.roomSessionID = "session"
    room.lastSequence = sequence
    room.stateVersion = version
    room.playback = playback()
    room.name = "Original demo"
    var event = envelope(sequence: sequence, version: version)
    event.snapshot = room
    return event
}

func boundary(sequence: UInt64 = 4, version: UInt64 = 3) -> Event {
    var event = envelope()
    event.recoveryComplete.throughSequence = sequence
    event.recoveryComplete.stateVersion = version
    event.recoveryComplete.playbackGeneration = 2
    return event
}

func recovered(sequence: UInt64 = 4, version: UInt64 = 3) throws -> RoomReplica {
    var value = RoomReplica(roomID: "room")
    try value.apply(snapshot(sequence: sequence, version: version))
    try value.apply(boundary(sequence: sequence, version: version))
    return value
}

final class RoomReplicaTests: XCTestCase {
    func testRequiresSnapshotAndBoundaryBeforeCommands() throws {
        var replica = RoomReplica(roomID: "room")
        XCTAssertThrowsError(try replica.apply(boundary()))
        XCTAssertThrowsError(try replica.stamp(.init()))
        try replica.apply(snapshot())
        XCTAssertTrue(replica.recovering)
        XCTAssertThrowsError(try replica.stamp(.init()))
        XCTAssertThrowsError(try replica.apply(boundary(sequence: 5)))
        try replica.apply(boundary())
        XCTAssertFalse(replica.recovering)
        let command = try replica.stamp(.init())
        XCTAssertEqual(command.clockID, "clock")
        XCTAssertEqual(command.roomSessionID, "session")
        XCTAssertEqual(command.expectedStateVersion, 3)
        XCTAssertThrowsError(try replica.apply(boundary()))
        XCTAssertThrowsError(try replica.apply(snapshot()))
    }

    func testInvalidSnapshotIsTransactional() throws {
        var invalid = snapshot()
        invalid.snapshot.playback.clockID = "other"
        var replica = RoomReplica(roomID: "room")
        XCTAssertThrowsError(try replica.apply(invalid))
        XCTAssertNil(replica.room)
        XCTAssertTrue(replica.recovering)
        try replica.apply(snapshot())
        XCTAssertEqual(replica.room?.name, "Original demo")
    }

    func testRejectsMismatchedSnapshotEnvelopes() {
        var values: [Event] = []
        var event = snapshot()
        event.clockID = "other"
        values.append(event)
        event = snapshot()
        event.sequence = 5
        values.append(event)
        event = snapshot()
        event.stateVersion = 4
        values.append(event)
        event = snapshot()
        event.snapshot.roomID = "other"
        values.append(event)
        for value in values {
            var replica = RoomReplica(roomID: "room")
            XCTAssertThrowsError(try replica.apply(value))
            XCTAssertNil(replica.room)
        }
    }

    func testSharedSequenceAndVersionValidation() throws {
        var replica = try recovered()
        var event = envelope(sequence: 5, version: 4)
        event.permissionChange.collaborativePlayback = true
        XCTAssertTrue(try replica.apply(event))
        XCTAssertFalse(try replica.apply(event))
        XCTAssertEqual(replica.room?.collaborativePlayback, true)
        event.sequence = 7
        XCTAssertThrowsError(try replica.apply(event))
        event.sequence = 6
        event.stateVersion = 3
        XCTAssertThrowsError(try replica.apply(event))
        event.stateVersion = 4
        event.clockID = "other"
        XCTAssertThrowsError(try replica.apply(event))
        XCTAssertEqual(replica.room?.lastSequence, 5)
        XCTAssertEqual(replica.room?.stateVersion, 4)
    }

    func testUnsignedCountersAndMaximumCursor() throws {
        let large = UInt64(Int64.max)
        var replica = try recovered(sequence: large, version: large)
        var event = envelope(sequence: large + 1, version: large + 1)
        event.queue = .init()
        try replica.apply(event)
        XCTAssertEqual(replica.room?.lastSequence, large + 1)
        XCTAssertEqual(replica.room?.stateVersion, large + 1)
        var maximum = try recovered(sequence: .max, version: .max)
        event.sequence = .max
        event.stateVersion = .max
        XCTAssertFalse(try maximum.apply(event))
        event.sequence = 0
        XCTAssertThrowsError(try maximum.apply(event))
    }

    func testPrivateRepliesDoNotAdvanceSharedState() throws {
        var replica = try recovered()
        var event = envelope(version: 99)
        event.commandAccepted.requestID = "request"
        event.commandAccepted.throughSequence = 8
        event.commandAccepted.stateVersion = 99
        try replica.apply(event)
        XCTAssertEqual(replica.room?.lastSequence, 4)
        XCTAssertEqual(replica.room?.stateVersion, 3)
        event.sequence = 5
        XCTAssertThrowsError(try replica.apply(event))
        event.sequence = 0
        event.stateVersion = 98
        XCTAssertThrowsError(try replica.apply(event))
    }

    func testRejectsSharedEventsAndConfirmationsBeforeRecovery() throws {
        var replica = RoomReplica(roomID: "room")
        try replica.apply(snapshot())
        var event = envelope(sequence: 5)
        event.queue = .init()
        XCTAssertThrowsError(try replica.apply(event))
        event = envelope()
        event.commandAccepted.requestID = "request"
        event.commandAccepted.stateVersion = 3
        XCTAssertThrowsError(try replica.apply(event))
        XCTAssertThrowsError(try replica.apply(envelope()))
        XCTAssertEqual(replica.room?.lastSequence, 4)
    }

    func testPresenceQueueHostAndPermissions() throws {
        var replica = try recovered()
        var event = envelope(sequence: 5, version: 4)
        event.presence.participantID = "guest"
        event.presence.joined = true
        try replica.apply(event)
        XCTAssertEqual(replica.room?.participantIds, ["host", "guest"])
        event.sequence = 6
        try replica.apply(event)
        XCTAssertEqual(replica.room?.participantIds, ["host", "guest"])
        event.sequence = 7
        event.presence.joined = false
        try replica.apply(event)
        XCTAssertEqual(replica.room?.participantIds, ["host"])
        event = envelope(sequence: 8, version: 5)
        event.hostTransfer.newHostID = "guest"
        try replica.apply(event)
        XCTAssertEqual(replica.room?.hostID, "guest")
        event = envelope(sequence: 9, version: 6)
        event.permissionChange.collaborativePlayback = true
        try replica.apply(event)
        XCTAssertEqual(replica.room?.collaborativePlayback, true)
        event = envelope(sequence: 10, version: 7)
        var item = Appljamkit_V1_QueueItem()
        item.id = "q"
        item.trackID = "demo:tone"
        event.queue.items = [item]
        try replica.apply(event)
        XCTAssertEqual(replica.room?.queue.items.first?.id, "q")
    }

    func testPreparationSchedulePlaybackAndEnd() throws {
        var replica = try recovered()
        var event = envelope(sequence: 5, version: 4)
        event.prepare.trackID = "demo:tone"
        event.prepare.provider = "demo"
        event.prepare.durationMillis = 30_000
        event.prepare.autoAdvance = true
        event.prepare.generation = 3
        try replica.apply(event)
        XCTAssertEqual(replica.room?.playback.status, .preparing)
        XCTAssertEqual(replica.room?.playback.autoAdvance, true)
        var state = playback(generation: 3)
        state.status = .scheduled
        state.durationMillis = 30_000
        state.scheduledStartElapsedNanos = 1000
        event = envelope(sequence: 6, version: 5)
        event.schedule.state = state
        event.schedule.generation = 3
        try replica.apply(event)
        XCTAssertEqual(replica.room?.playback, state)
        state.status = .playing
        event = envelope(sequence: 7, version: 6)
        event.playbackState = state
        try replica.apply(event)
        XCTAssertEqual(replica.room?.playback.status, .playing)
        event = envelope(sequence: 8, version: 7)
        event.roomEnded = .init()
        try replica.apply(event)
        XCTAssertTrue(replica.ended)
        XCTAssertThrowsError(try replica.stamp(.init()))
        event = envelope(sequence: 9, version: 8)
        event.queue = .init()
        XCTAssertThrowsError(try replica.apply(event))
        XCTAssertEqual(replica.room?.lastSequence, 8)
    }

    func testMalformedPlaybackDoesNotChangeReplica() throws {
        var invalid: [Playback] = []
        var value = playback()
        value.positionMillis = -1
        invalid.append(value)
        value = playback()
        value.durationMillis = 86_400_001
        invalid.append(value)
        value = playback()
        value.referenceServerElapsedNanos = -1
        invalid.append(value)
        value = playback()
        value.scheduledStartElapsedNanos = -1
        invalid.append(value)
        value = playback()
        value.autoAdvance = true
        invalid.append(value)
        value = playback()
        value.status = .ended
        value.durationMillis = 30
        value.positionMillis = 29
        invalid.append(value)
        value = playback()
        value.status = .UNRECOGNIZED(999)
        invalid.append(value)
        value = playback()
        value.status = .unspecified
        invalid.append(value)
        for state in invalid {
            var replica = try recovered()
            var event = envelope(sequence: 5, version: 4)
            event.playbackState = state
            XCTAssertThrowsError(try replica.apply(event))
            XCTAssertEqual(replica.room?.lastSequence, 4)
            XCTAssertEqual(replica.room?.playback, playback())
        }
    }

    func testOldGenerationCannotReplacePlayback() throws {
        var replica = try recovered()
        var event = envelope(sequence: 5, version: 4)
        event.playbackState = playback(generation: 1)
        try replica.apply(event)
        XCTAssertEqual(replica.room?.lastSequence, 5)
        XCTAssertEqual(replica.room?.playback.generation, 2)
    }

    func testScheduleGenerationMustMatchItsState() throws {
        var replica = try recovered()
        var event = envelope(sequence: 5, version: 4)
        event.schedule.generation = 3
        event.schedule.state = playback()
        XCTAssertThrowsError(try replica.apply(event))
        XCTAssertEqual(replica.room?.lastSequence, 4)
    }

    func testDecoderBoundsAndMalformedWire() throws {
        let bytes: [UInt8] = try snapshot().serializedBytes()
        XCTAssertEqual(try RoomEventDecoder.decode(bytes), snapshot())
        XCTAssertThrowsError(
            try RoomEventDecoder.decode(Array(repeating: 0, count: WireLimits.maximumMessageBytes + 1))
        ) {
            XCTAssertEqual($0 as? RoomDecodingError, .messageTooLarge)
        }
        XCTAssertThrowsError(try RoomEventDecoder.decode([0x62, 0xff]))
    }
}
