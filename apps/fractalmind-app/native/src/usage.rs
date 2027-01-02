//! Bounds what an unlocked session can be used for. A hostile page cannot read
//! the device keys, but it could ask the vault to decrypt and sign without end.
use std::time::Instant;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) enum Operation {
    /// Reading one body a person opened: a message, a result, a draft.
    Decrypt,
    /// Reading many goal titles at once, in the background.
    DecryptTitles(u32),
    /// A transaction or a signed host command.
    Sign,
}
struct Bucket {
    left: f64,
    size: f64,
    per_second: f64,
    at: Instant,
}
impl Bucket {
    fn new(size: f64, per_second: f64, now: Instant) -> Self {
        Self {
            left: size,
            size,
            per_second,
            at: now,
        }
    }
    fn take(&mut self, count: f64, now: Instant) -> bool {
        let passed = now.saturating_duration_since(self.at).as_secs_f64();
        self.left = (self.left + passed * self.per_second).min(self.size);
        self.at = now;
        if self.left < count {
            return false;
        }
        self.left -= count;
        true
    }
}
/// One session's allowance. Every read also makes a dozen chain requests, so
/// normal use stays far below these numbers.
pub(super) struct Allowance {
    decrypt: Bucket,
    titles: Bucket,
    sign: Bucket,
}
impl Allowance {
    pub(super) fn new(now: Instant) -> Self {
        Self {
            decrypt: Bucket::new(300.0, 1.0, now),
            titles: Bucket::new(200.0, 5.0, now),
            sign: Bucket::new(60.0, 0.5, now),
        }
    }
    pub(super) fn take(&mut self, operation: Operation, now: Instant) -> bool {
        match operation {
            Operation::Decrypt => self.decrypt.take(1.0, now),
            Operation::DecryptTitles(count) => self.titles.take(count.into(), now),
            Operation::Sign => self.sign.take(1.0, now),
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::time::Duration;
    #[test]
    fn allowances_run_out_and_refill_separately() {
        let start = Instant::now();
        let mut allowance = Allowance::new(start);
        assert!((0..60).all(|_| allowance.take(Operation::Sign, start)));
        assert!(!allowance.take(Operation::Sign, start));
        // Signing does not use up reading.
        assert!((0..300).all(|_| allowance.take(Operation::Decrypt, start)));
        assert!(!allowance.take(Operation::Decrypt, start));
        assert!(allowance.take(Operation::DecryptTitles(200), start));
        assert!(!allowance.take(Operation::DecryptTitles(1), start));
        let later = start + Duration::from_secs(2);
        assert!(allowance.take(Operation::Sign, later));
        assert!(!allowance.take(Operation::Sign, later));
        assert!(allowance.take(Operation::DecryptTitles(10), later));
        // A long pause refills to the limit, not beyond it.
        let much_later = start + Duration::from_secs(100_000);
        assert!((0..60).all(|_| allowance.take(Operation::Sign, much_later)));
        assert!(!allowance.take(Operation::Sign, much_later));
    }
}
