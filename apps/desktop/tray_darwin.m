//go:build darwin

#import <Cocoa/Cocoa.h>
extern void shengshuTrayAction(int action);

// Forward all Wails window delegate behaviour, only identifying window closes.
// Application Quit (Cmd+Q, Dock Quit) still uses Wails' application delegate.
@interface ShengshuWindowDelegate : NSObject <NSWindowDelegate>
@property(nonatomic, retain) id original;
@end
@implementation ShengshuWindowDelegate
- (BOOL)windowShouldClose:(NSWindow *)window {
    shengshuTrayAction(0);
    return [self.original windowShouldClose:window];
}
- (void)windowDidMiniaturize:(NSNotification *)notification {
    if ([self.original respondsToSelector:_cmd])
        [self.original windowDidMiniaturize:notification];
    shengshuTrayAction(3);
}
- (BOOL)respondsToSelector:(SEL)selector {
    return [super respondsToSelector:selector] || [self.original respondsToSelector:selector];
}
- (id)forwardingTargetForSelector:(SEL)selector { return self.original; }
- (void)dealloc { [_original release]; [super dealloc]; }
@end

@interface ShengshuTrayTarget : NSObject
- (void)showWindow:(id)sender;
- (void)quitApp:(id)sender;
@end
@implementation ShengshuTrayTarget
- (void)showWindow:(id)sender { shengshuTrayAction(1); }
- (void)quitApp:(id)sender { shengshuTrayAction(2); }
@end

static NSStatusItem *shengshuStatusItem;
static ShengshuTrayTarget *shengshuTrayTarget;
static ShengshuWindowDelegate *shengshuWindowDelegate;
static NSWindow *shengshuWindow;
static NSString *const desktopProductName = @"APKGo Desktop";

static void shengshuOnMain(void (^block)(void)) {
    if ([NSThread isMainThread]) block();
    else dispatch_sync(dispatch_get_main_queue(), block);
}

int shengshuWindowBackground(int minimisedOnly) {
    __block int handled = 0;
    shengshuOnMain(^{
        // Keep a recovery entry in the menu bar before removing the Dock icon.
        if (!shengshuWindow || !shengshuStatusItem) return;
        handled = 1;
        if (minimisedOnly && ![shengshuWindow isMiniaturized]) return;
        // Remove both the minimised thumbnail and application Dock icon.
        if ([shengshuWindow isMiniaturized]) [shengshuWindow deminiaturize:nil];
        [shengshuWindow orderOut:nil];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
    });
    return handled;
}

int shengshuWindowShow(void) {
    __block int handled = 0;
    shengshuOnMain(^{
        if (!shengshuWindow) return;
        [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
        if ([shengshuWindow isMiniaturized]) [shengshuWindow deminiaturize:nil];
        [shengshuWindow makeKeyAndOrderFront:nil];
        [NSApp activateIgnoringOtherApps:YES];
        handled = 1;
    });
    return handled;
}

int shengshuTrayStart(void) {
    __block int ready = 0;
    shengshuOnMain(^{
        for (NSWindow *window in [NSApp windows]) {
            if ([[window title] hasPrefix:desktopProductName] && [[window delegate] respondsToSelector:@selector(windowShouldClose:)]) {
                shengshuWindow = [window retain];
                break;
            }
        }
        if (!shengshuWindow) return;
        shengshuStatusItem = [[[NSStatusBar systemStatusBar] statusItemWithLength:NSSquareStatusItemLength] retain];
        if (!shengshuStatusItem || !shengshuStatusItem.button) return;
        shengshuTrayTarget = [[ShengshuTrayTarget alloc] init];
        NSImage *image = [[[NSImage alloc] initWithSize:NSMakeSize(18, 18)] autorelease];
        [image lockFocus];
        // Monochrome rendition of build/logo.svg for light/dark menu bars.
        [NSGraphicsContext saveGraphicsState];
        NSAffineTransform *transform = [NSAffineTransform transform];
        [transform translateXBy:0 yBy:18];
        [transform scaleXBy:18.0/128.0 yBy:-18.0/128.0];
        [transform concat];
        [[NSColor blackColor] setStroke];
        NSBezierPath *mark = [NSBezierPath bezierPath];
        mark.lineWidth = 10;
        mark.lineCapStyle = NSLineCapStyleRound;
        mark.lineJoinStyle = NSLineJoinStyleRound;
        [mark moveToPoint:NSMakePoint(32, 76)];
        [mark lineToPoint:NSMakePoint(52, 76)];
        [mark curveToPoint:NSMakePoint(76, 52) controlPoint1:NSMakePoint(65.255, 76) controlPoint2:NSMakePoint(76, 65.255)];
        [mark lineToPoint:NSMakePoint(76, 34)];
        [mark moveToPoint:NSMakePoint(62, 48)];
        [mark lineToPoint:NSMakePoint(76, 34)];
        [mark lineToPoint:NSMakePoint(90, 48)];
        [mark moveToPoint:NSMakePoint(32, 54)];
        [mark lineToPoint:NSMakePoint(46, 54)];
        [mark moveToPoint:NSMakePoint(32, 96)];
        [mark lineToPoint:NSMakePoint(58, 96)];
        [mark stroke];
        [NSGraphicsContext restoreGraphicsState];
        [image unlockFocus];
        [image setTemplate:YES];
        shengshuStatusItem.button.image = image;
        shengshuStatusItem.button.toolTip = [desktopProductName stringByAppendingString:@" · 本地应用发布"];
        NSMenu *menu = [[[NSMenu alloc] initWithTitle:desktopProductName] autorelease];
        NSMenuItem *show = [menu addItemWithTitle:@"显示窗口" action:@selector(showWindow:) keyEquivalent:@""];
        show.target = shengshuTrayTarget;
        [menu addItem:[NSMenuItem separatorItem]];
        NSMenuItem *quit = [menu addItemWithTitle:@"退出软件" action:@selector(quitApp:) keyEquivalent:@""];
        quit.target = shengshuTrayTarget;
        shengshuStatusItem.menu = menu;
        shengshuWindowDelegate = [[ShengshuWindowDelegate alloc] init];
        shengshuWindowDelegate.original = [shengshuWindow delegate];
        [shengshuWindow setDelegate:shengshuWindowDelegate];
        ready = 1;
    });
    return ready;
}

void shengshuTrayStop(void) {
    shengshuOnMain(^{
        if (shengshuWindowDelegate && [shengshuWindow delegate] == shengshuWindowDelegate)
            [shengshuWindow setDelegate:shengshuWindowDelegate.original];
        if (shengshuStatusItem) [[NSStatusBar systemStatusBar] removeStatusItem:shengshuStatusItem];
        [shengshuStatusItem release]; shengshuStatusItem = nil;
        [shengshuTrayTarget release]; shengshuTrayTarget = nil;
        [shengshuWindowDelegate release]; shengshuWindowDelegate = nil;
        [shengshuWindow release]; shengshuWindow = nil;
    });
}
