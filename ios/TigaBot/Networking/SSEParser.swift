import Foundation

/// One server-sent event.
struct SSEFrame: Equatable, Sendable {
    /// The `event:` field; nil for the default (message) event.
    var event: String?
    var id: String?
    var data: String
}

/// Incremental parser for a `text/event-stream` body.
///
/// Fed raw bytes rather than lines on purpose: `URLSession.AsyncBytes.lines`
/// drops empty lines, and an empty line is what ends an event.
struct SSEParser {
    private var line: [UInt8] = []
    private var event: String?
    private var id: String?
    private var data: [String] = []

    /// Returns a frame when `byte` completes one.
    mutating func feed(_ byte: UInt8) -> SSEFrame? {
        guard byte == UInt8(ascii: "\n") else {
            line.append(byte)
            return nil
        }
        if line.last == UInt8(ascii: "\r") { line.removeLast() }
        let text = String(decoding: line, as: UTF8.self)
        line.removeAll(keepingCapacity: true)
        return consume(line: text)
    }

    mutating func feed<Bytes: Sequence>(_ bytes: Bytes) -> [SSEFrame] where Bytes.Element == UInt8 {
        var frames: [SSEFrame] = []
        for byte in bytes {
            if let frame = feed(byte) { frames.append(frame) }
        }
        return frames
    }

    private mutating func consume(line: String) -> SSEFrame? {
        if line.isEmpty {
            // A blank line dispatches the event. One with no data (a lone
            // comment or id) is dropped, as the spec says.
            defer {
                event = nil
                id = nil
                data = []
            }
            guard !data.isEmpty else { return nil }
            return SSEFrame(event: event, id: id, data: data.joined(separator: "\n"))
        }
        if line.hasPrefix(":") { return nil }  // comment, e.g. the ": hb" heartbeat

        let field: Substring
        var value: Substring
        if let colon = line.firstIndex(of: ":") {
            field = line[..<colon]
            value = line[line.index(after: colon)...]
            if value.hasPrefix(" ") { value = value.dropFirst() }
        } else {
            field = line[...]
            value = ""
        }

        switch field {
        case "event": event = String(value)
        case "id": id = String(value)
        case "data": data.append(String(value))
        default: break
        }
        return nil
    }
}
