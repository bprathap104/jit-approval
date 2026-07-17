import React from "react";
import { ApprovalGatePage } from "./component/approval-gate-page";

const TITLE = "approval-gate";
const PATH = "/extensions/approval-gate";
const ICON = "fa-check-circle";

function initializeExtensions(win: any) {
  win.extensionsAPI = win.extensionsAPI || {};
  win.extensionsAPI.registerSystemLevelExtension(
    ApprovalGatePage,
    TITLE,
    PATH,
    ICON
  );
}

((win: any) => {
  initializeExtensions(win);
})(window);
