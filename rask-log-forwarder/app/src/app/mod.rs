pub mod application_initializer;
pub mod config;
pub mod docker;
pub mod initialization;
pub mod logging_system;
pub mod pipeline;
pub mod protocol;
pub mod service;
pub mod shutdown;
#[cfg(test)]
mod stop_and_resume_tests;

pub use application_initializer::{
    ApplicationInitializer, InitializationResult, InitializationStrategy,
};
pub use config::{Config, ConfigError, LogLevel};
pub use initialization::InitializationError;
pub use logging_system::{LoggingSystem, setup_logging_safe};
pub use service::{ServiceError, ServiceManager};
pub use shutdown::ShutdownHandle;

use clap::Parser;
use tracing::{error, info};

pub struct App {
    service_manager: ServiceManager,
}

impl App {
    /// Builds an [`App`] from CLI arguments and the process environment.
    ///
    /// # Errors
    ///
    /// Returns an error if configuration loading/validation fails or if
    /// [`Self::from_config`] fails to initialize the application.
    pub fn from_args<I, T>(args: I) -> Result<Self, Box<dyn std::error::Error + Send + Sync>>
    where
        I: IntoIterator<Item = T>,
        T: Into<std::ffi::OsString> + Clone,
    {
        let config = Config::from_args_and_env(args)?;
        Self::from_config(config)
    }

    /// Initializes an [`App`] from an already-constructed [`Config`].
    ///
    /// # Errors
    ///
    /// Returns an error if [`ApplicationInitializer::initialize`] or
    /// [`ServiceManager::new`] fails.
    pub fn from_config(config: Config) -> Result<Self, Box<dyn std::error::Error + Send + Sync>> {
        // Use the comprehensive ApplicationInitializer for memory-safe initialization
        let initializer = ApplicationInitializer::new();

        // Initialize application with comprehensive validation
        let init_result = initializer
            .initialize(&config)
            .map_err(|e| -> Box<dyn std::error::Error + Send + Sync> { Box::new(e) })?;

        info!("Starting rask-log-forwarder v{}", env!("CARGO_PKG_VERSION"));
        info!(
            "Configuration: target_service={:?}, endpoint={}, batch_size={}",
            config.target_service, config.endpoint, config.batch_size
        );
        info!(
            "Initialization completed in {}ms (strategy: {:?})",
            init_result.initialization_time_ms,
            initializer.determine_initialization_strategy(&config)
        );

        // Initialize service manager
        let service_manager = ServiceManager::new(config)?;

        Ok(Self { service_manager })
    }

    /// Runs the forwarder service until a shutdown signal is received.
    ///
    /// # Errors
    ///
    /// Returns an error if starting the service manager or waiting for shutdown
    /// fails.
    pub async fn run(mut self) -> Result<(), Box<dyn std::error::Error + Send + Sync>> {
        // Start the service
        let shutdown_handle = self.service_manager.start().await?;

        info!("rask-log-forwarder is running. Press Ctrl+C to stop.");

        // Wait for shutdown signal
        shutdown_handle.wait_for_shutdown().await?;

        info!("rask-log-forwarder stopped.");
        Ok(())
    }

    #[must_use]
    pub fn get_target_service(&self) -> &str {
        self.service_manager.get_target_service()
    }

    pub async fn health_check(&self) -> crate::reliability::HealthReport {
        self.service_manager.get_health_report().await
    }
}

// Note: setup_logging has been replaced with setup_logging_safe in logging_system.rs
// This eliminates all expect() calls and provides memory-safe initialization

#[must_use]
pub fn get_version() -> String {
    env!("CARGO_PKG_VERSION").to_string()
}

/// Main entry point for the application.
///
/// # Errors
///
/// Returns an error if the healthcheck subcommand, configuration loading, or
/// service execution fails.
pub async fn main() -> Result<(), Box<dyn std::error::Error + Send + Sync>> {
    let args: Vec<String> = std::env::args().collect();

    // Docker healthcheck subcommand (distroless image has no shell/curl).
    // Mirrors rask-log-aggregator: `/rask-log-forwarder healthcheck`.
    if args.get(1).map(String::as_str) == Some("healthcheck") {
        return crate::health_check().map_err(|e| {
            eprintln!("Healthcheck failed: {e}");
            e
        });
    }

    // Handle version flag specially
    if args.len() > 1 && (args[1] == "--version" || args[1] == "-V") {
        println!("rask-log-forwarder {}", get_version());
        return Ok(());
    }

    // Handle help flag
    if args.len() > 1 && (args[1] == "--help" || args[1] == "-h") {
        Config::parse_from(["rask-log-forwarder", "--help"]);
        return Ok(());
    }

    // Return the error instead of `process::exit(1)`: exiting directly would
    // terminate the process before the tracing subscriber gets a chance to
    // flush pending log records. Propagating up to `main()` in main.rs lets
    // the runtime unwind normally - the non-zero exit code is still produced
    // via `Result`'s `Termination` impl.
    let app = App::from_args(args).inspect_err(|e| {
        error!("Configuration error: {}", e);
    })?;

    app.run().await.inspect_err(|e| {
        error!("Application error: {}", e);
    })
}
