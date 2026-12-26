use chrono::{DateTime, SecondsFormat, TimeDelta, Utc};
use std::io;
use std::path::PathBuf;
use tokio::fs;

/// `ClickHouse` drops a log line one day after it was written, so older lines are not worth reading.
const LONGEST_CATCH_UP: TimeDelta = TimeDelta::days(1);

/// The Docker time of the last delivered line, kept in a file from a stop to the next start.
#[derive(Debug, Clone)]
pub struct ResumePoint {
    path: PathBuf,
}

impl ResumePoint {
    pub(crate) fn new(path: PathBuf) -> Self {
        Self { path }
    }

    /// Reads and removes the time, because a crash later on would otherwise send all lines since then again.
    pub(crate) async fn take(&self, now: DateTime<Utc>) -> io::Result<Option<DateTime<Utc>>> {
        let text = match fs::read_to_string(&self.path).await {
            Ok(text) => text,
            Err(e) if e.kind() == io::ErrorKind::NotFound => return Ok(None),
            Err(e) => return Err(e),
        };
        fs::remove_file(&self.path).await?;
        let time = DateTime::parse_from_rfc3339(text.trim()).map_err(io::Error::other)?;
        Ok(Some(time.to_utc().clamp(now - LONGEST_CATCH_UP, now)))
    }

    pub(crate) async fn save(&self, delivered_through: DateTime<Utc>) -> io::Result<()> {
        if let Some(directory) = self.path.parent() {
            fs::create_dir_all(directory).await?;
        }
        let time = delivered_through.to_rfc3339_opts(SecondsFormat::Nanos, true);
        fs::write(&self.path, time).await
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn at(time: &str) -> DateTime<Utc> {
        time.parse().unwrap()
    }

    #[tokio::test]
    async fn a_saved_time_is_given_once() {
        let dir = tempfile::tempdir().unwrap();
        let point = ResumePoint::new(dir.path().join("not-yet-there/resume-point"));
        let now = at("2026-01-02T00:00:00Z");
        assert_eq!(point.take(now).await.unwrap(), None);

        let delivered = at("2026-01-01T12:00:00.123456789Z");
        point.save(delivered).await.unwrap();

        assert_eq!(point.take(now).await.unwrap(), Some(delivered));
        assert_eq!(point.take(now).await.unwrap(), None);
    }

    #[tokio::test]
    async fn a_time_outside_the_last_day_is_moved_to_its_edge() {
        let dir = tempfile::tempdir().unwrap();
        let point = ResumePoint::new(dir.path().join("resume-point"));
        let now = at("2026-01-10T00:00:00Z");

        point.save(at("2026-01-01T00:00:00Z")).await.unwrap();
        let oldest = Some(at("2026-01-09T00:00:00Z"));
        assert_eq!(point.take(now).await.unwrap(), oldest);

        point.save(at("2026-02-01T00:00:00Z")).await.unwrap();
        assert_eq!(point.take(now).await.unwrap(), Some(now));
    }

    #[tokio::test]
    async fn a_file_without_a_time_is_an_error_only_once() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join("resume-point");
        std::fs::write(&path, "").unwrap();
        let point = ResumePoint::new(path);

        point.take(Utc::now()).await.unwrap_err();
        assert_eq!(point.take(Utc::now()).await.unwrap(), None);
    }
}
