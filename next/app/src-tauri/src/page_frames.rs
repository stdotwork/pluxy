//! WebView2 reports a navigation inside a frame only as `FrameNavigationStarting`, which wry
//! does not hook (it hooks the top document's `NavigationStarting`). WebKitGTK and WKWebView
//! give frame navigations to the webview's navigation handler already.
//!
//! When the page's app document's policy (`frame-src`) blocks the address too, WebView2 replaces
//! the frame's document with its own error page, and the navigation ends unsuccessfully without
//! being cancelled.
//!
//! The CSP that lets a device page load from `http://pluxy-app.localhost` lets it ask for the
//! https form too, which wry does not intercept.
use std::sync::mpsc;
use std::time::Duration;
use tauri::{Url, Webview};
use webview2_com::Microsoft::Web::WebView2::Win32::{
    ICoreWebView2_22, COREWEBVIEW2_WEB_ERROR_STATUS_OPERATION_CANCELED,
    COREWEBVIEW2_WEB_RESOURCE_CONTEXT_ALL, COREWEBVIEW2_WEB_RESOURCE_REQUEST_SOURCE_KINDS_ALL,
};
use webview2_com::{
    take_pwstr, NavigationCompletedEventHandler, NavigationStartingEventHandler,
    WebResourceRequestedEventHandler,
};
use windows::core::{w, Interface, HSTRING, PWSTR};

#[derive(Clone, Copy, Debug)]
pub enum FrameEnd {
    Loaded,
    Cancelled,
    Replaced(#[cfg_attr(not(feature = "native-test"), allow(dead_code))] i32),
}

pub fn watch(
    webview: &Webview,
    allow: impl Fn(&Url) -> bool + Send + 'static,
    ended: impl Fn(FrameEnd) + Send + 'static,
) -> Result<(), String> {
    let (tx, rx) = mpsc::channel();
    webview
        .with_webview(move |pw| {
            let env = pw.environment();
            let hooked = (|| unsafe {
                let core = pw.controller().CoreWebView2()?;
                let filter = HSTRING::from(crate::pages::refused_filter());
                match core.cast::<ICoreWebView2_22>() {
                    Ok(core) => core.AddWebResourceRequestedFilterWithRequestSourceKinds(
                        &filter,
                        COREWEBVIEW2_WEB_RESOURCE_CONTEXT_ALL,
                        COREWEBVIEW2_WEB_RESOURCE_REQUEST_SOURCE_KINDS_ALL,
                    )?,
                    Err(_) => core.AddWebResourceRequestedFilter(
                        &filter,
                        COREWEBVIEW2_WEB_RESOURCE_CONTEXT_ALL,
                    )?,
                }
                let mut token = Default::default();
                core.add_WebResourceRequested(
                    &WebResourceRequestedEventHandler::create(Box::new(move |_, args| {
                        let Some(args) = args else {
                            return Ok(());
                        };
                        let mut uri = PWSTR::null();
                        args.Request()?.Uri(&mut uri)?;
                        if crate::pages::refused_request(&take_pwstr(uri)) {
                            let refused =
                                env.CreateWebResourceResponse(None, 403, w!("Forbidden"), w!(""))?;
                            args.SetResponse(&refused)?;
                        }
                        Ok(())
                    })),
                    &mut token,
                )?;
                let mut token = Default::default();
                core.add_FrameNavigationStarting(
                    &NavigationStartingEventHandler::create(Box::new(move |_, args| {
                        let Some(args) = args else {
                            return Ok(());
                        };
                        let mut uri = Default::default();
                        let allowed = match args.Uri(&mut uri) {
                            Ok(()) => Url::parse(&take_pwstr(uri)).is_ok_and(|u| allow(&u)),
                            Err(_) => false,
                        };
                        args.SetCancel(!allowed)?;
                        Ok(())
                    })),
                    &mut token,
                )?;
                let mut token = Default::default();
                core.add_FrameNavigationCompleted(
                    &NavigationCompletedEventHandler::create(Box::new(move |_, args| {
                        let Some(args) = args else {
                            return Ok(());
                        };
                        let mut success = Default::default();
                        let succeeded = args.IsSuccess(&mut success).is_ok() && success.as_bool();
                        let mut status = Default::default();
                        let read = args.WebErrorStatus(&mut status).is_ok();
                        ended(if succeeded {
                            FrameEnd::Loaded
                        } else if read && status == COREWEBVIEW2_WEB_ERROR_STATUS_OPERATION_CANCELED
                        {
                            FrameEnd::Cancelled
                        } else {
                            FrameEnd::Replaced(status.0)
                        });
                        Ok(())
                    })),
                    &mut token,
                )
            })();
            let _ = tx.send(hooked.map_err(|e| e.to_string()));
        })
        .map_err(|e| e.to_string())?;
    match rx.recv_timeout(Duration::from_secs(10)) {
        Ok(r) => r.map_err(|e| format!("could not watch the page's frame: {e}")),
        Err(_) => Err("could not watch the page's frame".into()),
    }
}
