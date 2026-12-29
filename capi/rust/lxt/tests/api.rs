// The Terminal over the library, without a terminal of its own where it can have
// none: layout, errors, the queue's poll and wake, and the resize hook's lifetime
use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::Arc;
use std::time::{Duration, Instant};

use lxt::{
    cell_rune, Attr, Cell, ColorMode, CursorShape, Event, Extra, Key, Selection, TermColor,
    Terminal, Under, CLUSTER_FIRST, CLUSTER_MOST,
};

#[test]
fn a_cell_is_the_c_cell() {
    assert_eq!(
        (std::mem::size_of::<Cell>(), std::mem::align_of::<Cell>()),
        (12, 4)
    );
    assert_eq!(std::mem::offset_of!(Cell, attrs), 10);
    assert_eq!(cell_rune('a'), 'a');
    assert_eq!(cell_rune('\u{301}'), '\u{FFFD}');
    assert_eq!((Key::ENTER.0, (Attr::BOLD | Attr::ITALIC).0), (3, 5));
}

#[test]
fn a_mode_out_of_range_makes_no_terminal() {
    assert!(Terminal::new(Some(ColorMode(ColorMode::NONE.0 + 1))).is_err());
    assert!(Terminal::new(Some(ColorMode::TRUE_COLOR)).is_ok());
}

// Init needs a terminal; where the test has none, as in CI, it fails and says why
#[test]
fn init_without_a_terminal_fails_with_a_reason() {
    #[cfg(unix)]
    if std::fs::File::open("/dev/tty").is_ok() {
        return;
    }
    #[cfg(windows)]
    return;
    #[allow(unreachable_code)]
    {
        let t = Terminal::new(None).unwrap();
        t.set_signals(false).unwrap(); // given up before init, as after
        let err = t.init().unwrap_err();
        assert!(!err.message.is_empty(), "{err:?}");
    }
}

#[test]
fn a_frame_short_of_its_size_is_refused() {
    let t = Terminal::new(None).unwrap();
    let cells = vec![Cell::new(' ', [0; 3], [0; 3], Attr::NONE); 4];
    assert!(t.flush(&cells, 2, 2).is_ok());
    assert!(t.flush(&cells, 3, 2).is_err());
    let extras = vec![
        Extra {
            link: 1,
            under: [1, 2, 3],
            kind: Under::RGB
        };
        4
    ];
    assert!(t.flush_extras(&cells, &extras, 2, 2).is_ok());
    assert!(t.flush_extras(&cells, &extras[..3], 2, 2).is_err());
}

#[test]
fn a_number_names_what_it_was_told_last() {
    let t = Terminal::new(None).unwrap();
    assert!(t.set_cluster(CLUSTER_FIRST, "e\u{301}"));
    assert!(!t.set_cluster(CLUSTER_FIRST, ""));
    assert!(!t.set_cluster(CLUSTER_FIRST + CLUSTER_MOST, "e\u{301}"));
    assert!(t.set_link(1, "https://a.example/"));
    assert!(!t.set_link(1, "") && !t.set_link(0, "u:"));
    assert_eq!(
        (
            std::mem::size_of::<Extra>(),
            std::mem::offset_of!(Extra, kind)
        ),
        (8, 7)
    );
}

#[test]
fn a_shape_or_selection_the_library_lacks_is_refused() {
    let t = Terminal::new(None).unwrap();
    t.set_cursor_shape(CursorShape::BAR).unwrap();
    t.set_cursor_color(Some(0xff8000)).unwrap();
    t.set_cursor_color(None).unwrap();
    assert!(t
        .set_cursor_shape(CursorShape(CursorShape::HOLLOW.0 + 1))
        .is_err());
    assert!(!t.copy(Selection::PRIMARY, "")); // there is no terminal yet
    assert!(!t.copy(Selection(Selection::PRIMARY.0 + 1), ""));
    t.set_title("t").unwrap();
    t.bell().unwrap();
    t.ask_colors(&[TermColor(1), TermColor::BACKGROUND])
        .unwrap();
    assert_eq!(t.color(TermColor::BACKGROUND), None);
    assert!(t.ask_colors(&[TermColor(258)]).is_err());
}

#[test]
fn a_guard_is_an_absolute_path_and_a_finished_terminal_closed_at_every_poll() {
    let t = Terminal::new(None).unwrap();
    let refused = t.guard("lxt-guard").unwrap_err();
    assert!(refused.message.contains("absolute"), "{refused}");
    t.fini().unwrap();
    for _ in 0..2 {
        let mut events = Vec::new();
        t.poll(&mut events, None).unwrap();
        assert_eq!(events, [Event::Closed]);
    }
}

#[test]
fn a_wake_ends_a_poll_and_one_poll_runs_at_a_time() {
    let t = Arc::new(Terminal::new(None).unwrap());
    let mut events = Vec::new();
    assert_eq!(
        t.poll(&mut events, Some(Duration::from_millis(1))).unwrap(),
        0
    );

    let poller = {
        let t = Arc::clone(&t);
        std::thread::spawn(move || loop {
            match t.poll(&mut Vec::new(), None) {
                Err(e) if e.message.contains("another poll") => std::thread::yield_now(),
                done => return done,
            }
        })
    };
    let start = Instant::now();
    while t.poll(&mut events, Some(Duration::ZERO)).is_ok() {
        assert!(
            start.elapsed() < Duration::from_secs(5),
            "the second poll never found the first running"
        );
        std::thread::yield_now();
    }
    t.wake().unwrap();
    assert_eq!(poller.join().unwrap().unwrap(), 0);
    assert!(events.iter().all(|e| *e != Event::Closed));
    #[cfg(unix)]
    assert!(t.ready().unwrap() >= 0);
}

#[test]
fn a_hook_set_and_cleared_is_dropped_with_the_terminal() {
    let drops = Arc::new(AtomicUsize::new(0));
    struct Counted(Arc<AtomicUsize>);
    impl Drop for Counted {
        fn drop(&mut self) {
            self.0.fetch_add(1, Ordering::SeqCst);
        }
    }
    let t = Terminal::new(None).unwrap();
    let first = Counted(Arc::clone(&drops));
    t.on_resize(move |_, _| {
        let _ = &first;
    })
    .unwrap();
    let second = Counted(Arc::clone(&drops));
    t.on_resize(move |_, _| {
        let _ = &second;
    })
    .unwrap();
    assert_eq!(
        drops.load(Ordering::SeqCst),
        1,
        "the replaced hook is dropped"
    );
    t.clear_resize().unwrap();
    assert_eq!(drops.load(Ordering::SeqCst), 2);
    let third = Counted(Arc::clone(&drops));
    t.on_resize(move |_, _| {
        let _ = &third;
    })
    .unwrap();
    drop(t);
    assert_eq!(
        drops.load(Ordering::SeqCst),
        3,
        "the Terminal drops its hook"
    );
}
