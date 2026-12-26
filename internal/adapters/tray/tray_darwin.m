//go:build darwin && cgo

#import <Cocoa/Cocoa.h>
#include "tray_darwin.h"

extern void magpieTrayClicked(uint32_t handle);

// This is a .m file, not part of the cgo preamble, because the
// preamble is compiled twice (//export) and a class cannot be defined twice.

@interface MagpieTrayTarget : NSObject
- (void)clicked:(NSMenuItem *)sender;
@end

@implementation MagpieTrayTarget
// Runs on the main thread. The Go side hands the click to a goroutine.
- (void)clicked:(NSMenuItem *)sender {
	magpieTrayClicked((uint32_t)sender.tag);
}
@end

static NSStatusItem *statusItem;
static MagpieTrayTarget *target;

// onMain runs work on the main thread and waits for it. dispatch_sync
// from the main thread to its own queue would wait for itself for ever.
static void onMain(void (^work)(void)) {
	// A pool, because the caller's thread may be a Go thread with none.
	void (^pooled)(void) = ^{ @autoreleasepool { work(); } };
	if ([NSThread isMainThread]) { pooled(); } else { dispatch_sync(dispatch_get_main_queue(), pooled); }
}

static NSImage *makeIcon(const void *p1, int n1, const void *p2, int n2) {
	NSImage *img = [[NSImage alloc] initWithSize:NSMakeSize(18, 18)];
	NSBitmapImageRep *r1 = [NSBitmapImageRep imageRepWithData:[NSData dataWithBytes:p1 length:n1]];
	NSBitmapImageRep *r2 = [NSBitmapImageRep imageRepWithData:[NSData dataWithBytes:p2 length:n2]];
	if (!r1 || !r2) { return nil; }
	r1.size = NSMakeSize(18, 18);
	r2.size = NSMakeSize(18, 18); // twice the pixels in the same points: the 2x image
	[img addRepresentation:r1];
	[img addRepresentation:r2];
	[img setTemplate:YES]; // follows light and dark mode
	return img;
}

// trayStart creates the status item. It returns 0 on success, 1 if
// one exists already, 2 if the icon did not decode.
int trayStart(const void *p1, int n1, const void *p2, int n2) {
	__block int result = 0;
	onMain(^{
		if (statusItem) { result = 1; return; }
		NSImage *img = makeIcon(p1, n1, p2, n2);
		if (!img) { result = 2; return; }
		target = [MagpieTrayTarget new];
		statusItem = [[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength];
		statusItem.button.image = img;
		statusItem.button.toolTip = @"magpie";
		statusItem.menu = [NSMenu new];
	});
	return result;
}

void trayStop(void) {
	onMain(^{
		if (!statusItem) { return; }
		[[NSStatusBar systemStatusBar] removeStatusItem:statusItem];
		statusItem = nil;
		target = nil;
	});
}

// traySetDimmed draws the icon greyed out (on) or normally. It returns
// 0 on success, 1 if there is no status item.
int traySetDimmed(int on) {
	__block int result = 0;
	onMain(^{
		if (!statusItem) { result = 1; return; }
		statusItem.button.appearsDisabled = on ? YES : NO;
	});
	return result;
}

static NSMenu *buildMenu(NSArray *nodes) {
	NSMenu *menu = [NSMenu new];
	menu.autoenablesItems = NO; // we say what is enabled
	for (NSDictionary *n in nodes) {
		if ([n[@"s"] boolValue]) { [menu addItem:[NSMenuItem separatorItem]]; continue; }
		NSString *title = n[@"t"] ?: @"";
		NSInteger handle = [n[@"h"] integerValue];
		NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:title
			action:(handle ? @selector(clicked:) : NULL) keyEquivalent:@""];
		if (handle) { item.target = target; item.tag = handle; }
		NSArray *kids = n[@"k"];
		// A line nobody can click would look live and do nothing.
		item.enabled = !([n[@"d"] boolValue] || (!handle && kids.count == 0));
		item.state = [n[@"c"] boolValue] ? NSControlStateValueOn : NSControlStateValueOff;
		if (kids.count > 0) {
			NSMenu *sub = buildMenu(kids);
			sub.title = title;
			item.submenu = sub;
		}
		[menu addItem:item];
	}
	return menu;
}

// trayMenu replaces the menu with the one in json. It returns 0 on
// success, 1 if there is no status item, 2 if the json is bad.
int trayMenu(const char *json, int n) {
	__block int result = 0;
	@autoreleasepool {
	NSData *data = [NSData dataWithBytes:json length:n];
	onMain(^{
		if (!statusItem) { result = 1; return; }
		id nodes = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
		if (![nodes isKindOfClass:[NSArray class]]) { result = 2; return; }
		statusItem.menu = buildMenu(nodes);
	});
	}
	return result;
}
