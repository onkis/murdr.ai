import Foundation

/// What the thread stream delivers.
enum StreamEvent: Equatable, Sendable {
    /// A stored message row, new to this connection.
    case row(AgentMessage)
    /// A piece of assistant text for a turn that is still running.
    case delta(StreamDelta)
}

/// Server-sent-events client for `GET /api/openhands/thread/:id/stream`.
///
/// Wire format (`StreamOpenHandsMessages` in `pkg/handlers/openhands.go`):
///
///     id: <unixNanos>:<rowUUID>
///     data: {"id":"…","kind":"assistant_text",…}     // a stored row
///
///     event: delta
///     data: {"parent_user_message_id":"…","seq":3,"text":"…"}
///
///     : hb                                            // heartbeat, every 25s
///
/// The server honours `Last-Event-ID` and replays missed rows, so resuming only
/// takes remembering the last id seen. Deltas have no id and are never
/// replayed.
///
/// Main-actor isolated on purpose: the loop is entirely I/O waits, the frames
/// are small, and the consumer is a view model.
///
/// iOS tears down connections when the app backgrounds, so the caller cancels
/// on background and restarts on foreground, handing `lastEventId` back. See
/// `ChatViewModel`.
@MainActor
final class AgentMessageStream {
    private let client: APIClient
    private let threadId: String
    private let since: Date?

    /// The id of the most recent row frame seen. Hand this to the next
    /// `AgentMessageStream` to resume without gaps.
    private(set) var lastEventId: String?

    /// - Parameter since: where to start when there is no `lastEventId` yet;
    ///   rows created after it are replayed on connect.
    init(client: APIClient, threadId: String, lastEventId: String? = nil, since: Date? = nil) {
        self.client = client
        self.threadId = threadId
        self.lastEventId = lastEventId
        self.since = since
    }

    /// Yields events as they arrive. Finishes when the server closes the
    /// stream; throws on transport or auth failure.
    func events() -> AsyncThrowingStream<StreamEvent, Error> {
        let client = client
        let request: URLRequest
        do {
            request = try client.streamRequest(threadId: threadId, lastEventId: lastEventId, since: since)
        } catch {
            return AsyncThrowingStream { $0.finish(throwing: error) }
        }

        return AsyncThrowingStream { continuation in
            let task = Task { @MainActor in
                do {
                    let (bytes, response) = try await client.bytes(for: request)
                    try client.validate(response, body: "")

                    var parser = SSEParser()
                    for try await byte in bytes {
                        guard let frame = parser.feed(byte) else { continue }
                        if let id = frame.id { self.lastEventId = id }
                        if let event = Self.decode(frame) {
                            continuation.yield(event)
                        }
                    }
                    continuation.finish()
                } catch is CancellationError {
                    continuation.finish()
                } catch {
                    continuation.finish(throwing: error)
                }
            }
            continuation.onTermination = { _ in task.cancel() }
        }
    }

    /// Turns a frame into an event. A frame that does not decode is skipped
    /// rather than ending the stream: the server can add event types and row
    /// shapes without this client.
    nonisolated static func decode(_ frame: SSEFrame) -> StreamEvent? {
        let data = Data(frame.data.utf8)
        switch frame.event {
        case nil, "message":
            return (try? APIClient.decoder.decode(AgentMessage.self, from: data)).map(StreamEvent.row)
        case "delta":
            return (try? APIClient.decoder.decode(StreamDelta.self, from: data)).map(StreamEvent.delta)
        default:
            return nil
        }
    }
}
