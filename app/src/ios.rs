use std::cell::RefCell;
use std::path::PathBuf;
use std::sync::Mutex;

use block2::RcBlock;
use objc2::ffi::class_addMethod;
use objc2::rc::Retained;
use objc2::runtime::{AnyClass, AnyObject, Imp, ProtocolObject, Sel};
use objc2::{ClassType, DefinedClass, MainThreadMarker, MainThreadOnly, define_class, msg_send, sel};
use objc2_foundation::{NSArray, NSDictionary, NSError, NSObject, NSObjectProtocol, NSSet, NSString, NSURL};
use objc2_ui_kit::{
    UIActivityType, UIActivityViewController, UIApplication, UIDocumentPickerDelegate, UIDocumentPickerViewController, UIOpenURLContext, UIPasteboard,
    UIScene, UISceneConnectionOptions, UISceneDelegate, UISceneSession, UIUserInterfaceStyle, UIViewController, UIWindow, UIWindowScene,
    UIWindowSceneDelegate,
};
use objc2_uniform_type_identifiers::UTType;
use tokio::sync::oneshot;

static LINK: Mutex<Option<String>> = Mutex::new(None);

thread_local! {
    static PICKER: RefCell<Option<Retained<PickerDelegate>>> = const { RefCell::new(None) };
}

fn keep_link(contexts: &NSSet<UIOpenURLContext>) {
    for c in contexts.iter() {
        if let Some(s) = c.URL().absoluteString() {
            *LINK.lock().unwrap() = Some(s.to_string());
        }
    }
}

define_class!(
    #[unsafe(super = NSObject)]
    #[thread_kind = MainThreadOnly]
    #[name = "BlockHostSceneDelegate"]
    struct SceneDelegate;

    unsafe impl NSObjectProtocol for SceneDelegate {}

    unsafe impl UISceneDelegate for SceneDelegate {
        #[unsafe(method(scene:willConnectToSession:options:))]
        fn will_connect(&self, _scene: &UIScene, _session: &UISceneSession, options: Option<&UISceneConnectionOptions>) {
            let Some(options) = options else { return };
            let contexts: Option<Retained<NSSet<UIOpenURLContext>>> = unsafe { msg_send![options, URLContexts] };
            if let Some(contexts) = contexts {
                keep_link(&contexts);
            }
        }

        #[unsafe(method(scene:openURLContexts:))]
        fn open_urls(&self, _scene: &UIScene, contexts: &NSSet<UIOpenURLContext>) {
            keep_link(contexts);
        }
    }

    unsafe impl UIWindowSceneDelegate for SceneDelegate {}
);

struct PickerState {
    done: RefCell<Option<oneshot::Sender<Vec<PathBuf>>>>,
}

define_class!(
    #[unsafe(super = NSObject)]
    #[thread_kind = MainThreadOnly]
    #[name = "BlockHostPickerDelegate"]
    #[ivars = PickerState]
    struct PickerDelegate;

    unsafe impl NSObjectProtocol for PickerDelegate {}

    unsafe impl UIDocumentPickerDelegate for PickerDelegate {
        #[unsafe(method(documentPicker:didPickDocumentsAtURLs:))]
        fn picked(&self, _picker: &UIDocumentPickerViewController, urls: &NSArray<NSURL>) {
            let files = urls.iter().filter_map(|u| u.path()).map(|p| PathBuf::from(p.to_string())).collect();
            self.finish(files);
        }

        #[unsafe(method(documentPickerWasCancelled:))]
        fn cancelled(&self, _picker: &UIDocumentPickerViewController) {
            self.finish(Vec::new());
        }
    }
);

impl PickerDelegate {
    fn new(mtm: MainThreadMarker, tx: oneshot::Sender<Vec<PathBuf>>) -> Retained<Self> {
        let this = Self::alloc(mtm).set_ivars(PickerState { done: RefCell::new(Some(tx)) });
        unsafe { msg_send![super(this), init] }
    }

    fn finish(&self, files: Vec<PathBuf>) {
        if let Some(tx) = self.ivars().done.borrow_mut().take() {
            let _ = tx.send(files);
        }
    }
}

extern "C-unwind" fn zero(_this: &AnyObject, _cmd: Sel) -> isize {
    0
}

extern "C-unwind" fn one(_this: &AnyObject, _cmd: Sel) -> isize {
    1
}

fn plain_typing() {
    let Some(cls) = AnyClass::get(c"WinitUIView") else { return };
    let cls = cls as *const AnyClass as *mut AnyClass;
    let zero: extern "C-unwind" fn(&AnyObject, Sel) -> isize = zero;
    let one: extern "C-unwind" fn(&AnyObject, Sel) -> isize = one;
    let (zero, one): (Imp, Imp) = unsafe { (std::mem::transmute(zero), std::mem::transmute(one)) };
    let methods = [
        (sel!(autocapitalizationType), zero),
        (sel!(autocorrectionType), one),
        (sel!(spellCheckingType), one),
        (sel!(smartQuotesType), one),
        (sel!(smartDashesType), one),
        (sel!(smartInsertDeleteType), one),
    ];
    for (name, imp) in methods {
        unsafe { class_addMethod(cls, name, imp, c"q@:".as_ptr()) };
    }
}

pub fn before_start() {
    let _ = SceneDelegate::class();
    if let Ok(list) = std::fs::read_dir(std::env::temp_dir()) {
        for e in list.flatten() {
            let p = e.path();
            let _ = if p.is_dir() { std::fs::remove_dir_all(&p) } else { std::fs::remove_file(&p) };
        }
    }
}

pub fn after_start() {
    plain_typing();
}

pub fn take_link() -> Option<String> {
    LINK.lock().unwrap().take()
}

fn on_main(f: impl FnOnce(MainThreadMarker) + Send + 'static) {
    if let Some(mtm) = MainThreadMarker::new() {
        f(mtm);
        return;
    }
    let _ = slint::invoke_from_event_loop(move || {
        if let Some(mtm) = MainThreadMarker::new() {
            f(mtm);
        }
    });
}

fn window(mtm: MainThreadMarker) -> Option<Retained<UIWindow>> {
    for scene in UIApplication::sharedApplication(mtm).connectedScenes().iter() {
        if let Some(ws) = scene.downcast_ref::<UIWindowScene>() {
            if let Some(w) = ws.windows().iter().find(|w| w.rootViewController().is_some()) {
                return Some(w);
            }
        }
    }
    None
}

fn top(mtm: MainThreadMarker) -> Option<Retained<UIViewController>> {
    let mut vc = window(mtm)?.rootViewController()?;
    while let Some(next) = vc.presentedViewController() {
        vc = next;
    }
    Some(vc)
}

pub fn open_url(url: &str) {
    let url = url.to_string();
    on_main(move |mtm| {
        let Some(u) = NSURL::URLWithString(&NSString::from_str(&url)) else { return };
        unsafe { UIApplication::sharedApplication(mtm).openURL_options_completionHandler(&u, &NSDictionary::new(), None) };
    });
}

pub fn clipboard() -> Option<String> {
    unsafe { UIPasteboard::generalPasteboard().string() }.map(|s| s.to_string())
}

pub fn set_clipboard(text: &str) {
    unsafe { UIPasteboard::generalPasteboard().setString(Some(&NSString::from_str(text))) };
}

pub fn keep_awake(on: bool) {
    on_main(move |mtm| UIApplication::sharedApplication(mtm).setIdleTimerDisabled(on));
}

pub fn set_appearance(choice: i32) {
    on_main(move |mtm| {
        let style = match choice {
            1 => UIUserInterfaceStyle::Light,
            2 => UIUserInterfaceStyle::Dark,
            _ => UIUserInterfaceStyle::Unspecified,
        };
        if let Some(w) = window(mtm) {
            w.setOverrideUserInterfaceStyle(style);
        }
    });
}

pub async fn pick_files() -> Vec<PathBuf> {
    let (tx, rx) = oneshot::channel();
    on_main(move |mtm| {
        let Some(vc) = top(mtm) else { return };
        let Some(any) = UTType::typeWithIdentifier(&NSString::from_str("public.item")) else { return };
        let types = NSArray::from_retained_slice(&[any]);
        let picker = UIDocumentPickerViewController::initForOpeningContentTypes_asCopy(UIDocumentPickerViewController::alloc(mtm), &types, true);
        picker.setAllowsMultipleSelection(true);
        let delegate = PickerDelegate::new(mtm, tx);
        picker.setDelegate(Some(ProtocolObject::from_ref(&*delegate)));
        PICKER.with(|p| *p.borrow_mut() = Some(delegate));
        vc.presentViewController_animated_completion(&picker, true, None);
    });
    rx.await.unwrap_or_default()
}

pub fn share(file: PathBuf) {
    on_main(move |mtm| {
        let Some(vc) = top(mtm) else { return };
        let url = NSURL::fileURLWithPath(&NSString::from_str(&file.to_string_lossy()));
        let item: Retained<AnyObject> = url.into_super().into_super();
        let items = NSArray::from_retained_slice(&[item]);
        let sheet = unsafe {
            UIActivityViewController::initWithActivityItems_applicationActivities(UIActivityViewController::alloc(mtm), &items, None)
        };
        let done = RcBlock::new(move |kind: *mut UIActivityType, _ok: objc2::runtime::Bool, _items: *mut NSArray, _err: *mut NSError| {
            if kind.is_null() {
                let _ = std::fs::remove_file(&file);
            }
        });
        unsafe { sheet.setCompletionWithItemsHandler(RcBlock::as_ptr(&done)) };
        vc.presentViewController_animated_completion(&sheet, true, None);
    });
}
