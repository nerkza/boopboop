import os
@preconcurrency import UserNotifications

/// Runs before a push with `mutable-content` is shown. Boop Boop uses it to:
/// 1. turn the `actions` in the payload into real notification buttons (iOS only
///    shows buttons for categories registered ahead of time, and the labels are
///    per-event, so the category is registered here, just in time);
/// 2. add a subtitle with the level and tags from the payload.
///
/// The categories callback and `serviceExtensionTimeWillExpire()` can run on
/// different threads at the same time. The handler is kept behind a lock and
/// taken out exactly once, so the content handler is never called twice.
final class NotificationService: UNNotificationServiceExtension, @unchecked Sendable {
    private struct Pending {
        var handler: ((UNNotificationContent) -> Void)?
        var content: UNMutableNotificationContent?
    }

    private let pending = OSAllocatedUnfairLock<Pending>(uncheckedState: Pending())

    override func didReceive(_ request: UNNotificationRequest, withContentHandler contentHandler: @escaping (UNNotificationContent) -> Void) {
        guard let mutable = request.content.mutableCopy() as? UNMutableNotificationContent else {
            contentHandler(request.content)
            return
        }

        let info = request.content.userInfo
        if mutable.subtitle.isEmpty, let subtitle = NotificationSubtitle.make(userInfo: info) {
            mutable.subtitle = subtitle
        }
        pending.withLockUnchecked { $0 = Pending(handler: contentHandler, content: mutable) }

        let actions = NotificationActions.parse(info)
        guard !actions.isEmpty, let eventID = info["event_id"] as? String else { return finish() }

        let categoryID = NotificationActions.categoryID(eventID: eventID)
        let buttons = actions.enumerated().map { i, a in
            UNNotificationAction(identifier: NotificationActions.actionID(index: i), title: a.label, options: [.foreground])
        }
        let category = UNNotificationCategory(identifier: categoryID, actions: buttons, intentIdentifiers: [], options: [])
        let center = UNUserNotificationCenter.current()
        center.getNotificationCategories { [self] existing in
            // setNotificationCategories replaces the whole set, so keep what is there
            // (minus stale per-event categories, which pile up otherwise).
            var keep = existing.filter { !$0.identifier.hasPrefix(NotificationActions.categoryPrefix) }
            keep.insert(category)
            center.setNotificationCategories(keep)
            finish(categoryID: categoryID)
        }
    }

    override func serviceExtensionTimeWillExpire() {
        finish()
    }

    /// Delivers the content once. Later calls do nothing.
    private func finish(categoryID: String? = nil) {
        let delivery: (handler: (UNNotificationContent) -> Void, content: UNNotificationContent)? = pending.withLockUnchecked { state in
            guard let handler = state.handler, let content = state.content else { return nil }
            if let categoryID { content.categoryIdentifier = categoryID }
            state = Pending()
            return (handler, content)
        }
        if let delivery { delivery.handler(delivery.content) }
    }
}
