#[cfg(unix)]
mod unix;
#[cfg(unix)]
pub(crate) use unix::*;

#[cfg(windows)]
pub(crate) mod windows;
#[cfg(windows)]
pub(crate) use windows::{
    kill_group, leader, read_some, term_group, term_process, Child, ChildStderr, ChildStdin,
    ChildStdout, Pin, Successor,
};

#[cfg(test)]
#[path = "../owned_tests.rs"]
mod tests;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(crate) enum Leader {
    Running,
    Exited,
    #[cfg_attr(windows, allow(dead_code))]
    Gone,
}
