use std::sync::atomic::{AtomicBool, Ordering};

// The main WebView owns the persisted preference and sends its resolved locale.
static ENGLISH: AtomicBool = AtomicBool::new(false);

pub fn set_locale(tag: &str) -> Result<(), &'static str> {
    let english = match tag {
        "en-US" => true,
        "zh-CN" => false,
        _ => return Err("unsupported_locale"),
    };
    ENGLISH.store(english, Ordering::Relaxed);
    Ok(())
}

pub fn locale() -> &'static str {
    text("zh-CN", "en-US")
}

pub fn text(zh: &'static str, en: &'static str) -> &'static str {
    if ENGLISH.load(Ordering::Relaxed) {
        en
    } else {
        zh
    }
}

// Keep Rust's compile-time placeholder checks for both translations.
macro_rules! localized_format {
    ($zh:literal, $en:literal $(, $arg:expr)* $(,)?) => {
        if crate::i18n::locale() == "en-US" {
            format!($en $(, $arg)*)
        } else {
            format!($zh $(, $arg)*)
        }
    };
}

#[cfg(test)]
mod tests {
    #[test]
    fn language_switch() {
        let name = "XDesk";
        super::set_locale("en-US").unwrap();
        assert_eq!(
            localized_format!("显示 {name}", "Show {name}"),
            "Show XDesk"
        );
        assert!(super::set_locale("bad").is_err());
        assert_eq!(super::locale(), "en-US");
        super::set_locale("zh-CN").unwrap();
        assert_eq!(localized_format!("显示 {}", "Show {}", name), "显示 XDesk");
    }
}
