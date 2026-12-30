// SPDX-License-Identifier: GPL-3.0-or-later
#import <Foundation/Foundation.h>
#import <objc/message.h>
#import <objc/runtime.h>
#include <dlfcn.h>
#include <stdbool.h>

// With Liquid Glass turned off (Settings, "Older looks"), whatever SpringBoard still asks glass
// for gets the blur of iOS 18's bars (tools/fwprep/cache.go: noGlass). iOS 18 had recipes of
// their own for the dock, folders and Control Center's modules, which 24B156 still has beside
// its glass: give those views theirs. Each asks for its glass with a method of its own.
#define SEND(type, ...) ((type(*)(id, SEL, ##__VA_ARGS__))objc_msgSend)
static SEL sel(const char *name) { return sel_registerName(name); }

static id dock, folder, module, button;

// A blur of a recipe for light and one for dark. UIBlurEffect's own method for this takes only
// the recipes UIKit knows, and not the dock's.
static id blur(NSString *light, NSString *dark, NSBundle *bundle) {
  id recipe = SEND(id, id, id, id)([NSClassFromString(@"_UIBlurEffectCoreMaterialImpl") alloc],
                                   sel("initWithLightMaterial:darkMaterial:bundle:"), light, dark, bundle);
  id effect = SEND(id, id)([NSClassFromString(@"UIBlurEffect") alloc], sel("_initWithImplementation:"), recipe);
  [recipe release];
  return effect;
}

static void setBackground(id view, id material) { SEND(void, id)(view, sel("_setBackground:"), material); }
static void dockBlur(id self, SEL cmd) { setBackground(self, dock); }
static void folderBlur(id self, SEL cmd) { setBackground(self, folder); }
static void moduleBlur(id self, SEL cmd) { setBackground(self, module); }
static void buttonFill(id self, SEL cmd) { setBackground(self, button); }

// What the glass was to be like (its grouping, style) means nothing to a blur, which takes its
// style from the view.
static const struct { const char *name; void (*blur)(id, SEL); } methods[] = {
  {"sbh_applyDockGlass", dockBlur},
  {"sbh_applyDockGlassWithGrouping:", dockBlur},
  {"sbh_applyDockGlassWithUserInterfaceStyle:", dockBlur},
  {"sbh_applyDockGlassWithGrouping:userInterfaceStyle:", dockBlur},
  {"sbh_applyFolderGlass", folderBlur},
  {"sbh_applyFolderGlassWithGrouping:", folderBlur},
  {"sbh_applyFolderGlassWithGrouping:userInterfaceStyle:", folderBlur},
  {"sbh_applyAppLibraryPodGlass", folderBlur},
  {"sbh_applyAppLibraryPodGlassWithGrouping:", folderBlur},
  {"sbh_applySearchPillGlassWithUserInterfaceStyle:grouping:", folderBlur},
  {"ccui_applyGlass", moduleBlur},
  {"ccui_applyGlassWithGrouping:", moduleBlur},
  {"ccui_applySubduedGlass", moduleBlur},
  {"ccui_applySubduedGlassWithGrouping:", moduleBlur},
  {"ccui_applyGalleryGlass", moduleBlur},
  {"ccui_applyGalleryGlassWithGrouping:", moduleBlur},
  {"ccui_applyClearGlass", buttonFill},
};

__attribute__((constructor)) static void installBlurs(void) {
  bool (*enabled)(const char *, const char *) =
    (bool (*)(const char *, const char *))dlsym(RTLD_DEFAULT, "_os_feature_enabled_impl");
  if (!enabled || enabled("SwiftUI", "Solarium")) return;
  @autoreleasepool {
    Class view = NSClassFromString(@"UIView"), home = NSClassFromString(@"SBDockView");
    if (!home || !class_getInstanceMethod(view, sel("_setBackground:")) ||
        !class_getInstanceMethod(NSClassFromString(@"_UIBlurEffectCoreMaterialImpl"),
                                 sel("initWithLightMaterial:darkMaterial:bundle:")) ||
        !class_getInstanceMethod(NSClassFromString(@"UIBlurEffect"), sel("_initWithImplementation:"))) return;
    dock = blur(@"dockLight", @"dockDark", nil);
    folder = blur(@"folderLight", @"folderDark", [NSBundle bundleForClass:home]);
    module = blur(@"modules", @"modules", nil);
    button = [SEND(id, double, double)(NSClassFromString(@"UIColor"), sel("colorWithWhite:alpha:"), 1, 0.1) retain];
    for (unsigned i = 0; i < sizeof methods / sizeof *methods; ++i) {
      Method method = class_getInstanceMethod(view, sel(methods[i].name));
      if (method) method_setImplementation(method, (IMP)methods[i].blur);
    }
  }
}
