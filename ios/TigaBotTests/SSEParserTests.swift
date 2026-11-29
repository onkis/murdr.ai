import XCTest
@testable import TigaBot

final class SSEParserTests: XCTestCase {
    private func frames(_ text: String) -> [SSEFrame] {
        var parser = SSEParser()
        return parser.feed(Array(text.utf8))
    }

    func testDefaultFrame() {
        XCTAssertEqual(
            frames("id: 17:abc\ndata: {\"id\":\"abc\"}\n\n"),
            [SSEFrame(event: nil, id: "17:abc", data: "{\"id\":\"abc\"}")]
        )
    }

    func testDeltaFrameHasEventAndNoId() {
        XCTAssertEqual(
            frames("event: delta\ndata: {\"seq\":1}\n\n"),
            [SSEFrame(event: "delta", id: nil, data: "{\"seq\":1}")]
        )
    }

    func testHeartbeatProducesNothing() {
        XCTAssertEqual(frames(": hb\n\n"), [])
        XCTAssertEqual(
            frames(": hb\n\nid: 1:a\ndata: x\n\n: hb\n\n"),
            [SSEFrame(event: nil, id: "1:a", data: "x")]
        )
    }

    func testFieldsDoNotLeakBetweenFrames() {
        XCTAssertEqual(
            frames("event: delta\ndata: a\n\nid: 2:b\ndata: b\n\n"),
            [
                SSEFrame(event: "delta", id: nil, data: "a"),
                SSEFrame(event: nil, id: "2:b", data: "b"),
            ]
        )
    }

    func testMultiLineDataAndCRLF() {
        XCTAssertEqual(
            frames("data: one\r\ndata: two\r\n\r\n"),
            [SSEFrame(event: nil, id: nil, data: "one\ntwo")]
        )
    }

    func testOnlyOneLeadingSpaceIsStripped() {
        XCTAssertEqual(frames("data:  two spaces\n\n").first?.data, " two spaces")
        XCTAssertEqual(frames("data:none\n\n").first?.data, "none")
    }

    func testFrameSplitAcrossChunks() {
        var parser = SSEParser()
        let whole = "id: 9:z\ndata: {\"text\":\"héllo\"}\n\n"
        let bytes = Array(whole.utf8)
        var collected: [SSEFrame] = []
        // Every possible split point, including the middle of the "é".
        for split in 0...bytes.count {
            collected += parser.feed(bytes[..<split])
            collected += parser.feed(bytes[split...])
        }
        XCTAssertEqual(collected.count, bytes.count + 1)
        XCTAssertTrue(collected.allSatisfy { $0 == SSEFrame(event: nil, id: "9:z", data: "{\"text\":\"héllo\"}") })
    }

    func testIncompleteFrameIsHeld() {
        var parser = SSEParser()
        XCTAssertEqual(parser.feed(Array("id: 1:a\ndata: x\n".utf8)), [])
        XCTAssertEqual(parser.feed(Array("\n".utf8)), [SSEFrame(event: nil, id: "1:a", data: "x")])
    }

    // MARK: Decoding frames into events

    func testDecodeRowAndDelta() {
        let row = SSEFrame(
            event: nil, id: "1:a",
            data: #"{"id":"a","content":"hi","kind":"assistant_text","parent_user_message_id":"p"}"#
        )
        guard case .row(let message)? = AgentMessageStream.decode(row) else { return XCTFail("expected a row") }
        XCTAssertEqual(message.id, "a")
        XCTAssertEqual(message.resolvedKind, .assistantText)

        let delta = SSEFrame(event: "delta", id: nil, data: #"{"parent_user_message_id":"p","seq":2,"text":"lo"}"#)
        XCTAssertEqual(
            AgentMessageStream.decode(delta),
            .delta(StreamDelta(parentUserMessageId: "p", seq: 2, text: "lo"))
        )
    }

    func testUndecodableOrUnknownFramesAreSkipped() {
        XCTAssertNil(AgentMessageStream.decode(SSEFrame(event: nil, id: "1:a", data: "not json")))
        XCTAssertNil(AgentMessageStream.decode(SSEFrame(event: "something_new", id: nil, data: "{}")))
    }
}
