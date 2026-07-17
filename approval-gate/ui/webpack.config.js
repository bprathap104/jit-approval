const path = require("path");
const webpack = require("webpack");
const TerserWebpackPlugin = require("terser-webpack-plugin");

const extName = "approval-gate";

module.exports = {
  mode: "production",
  entry: {
    extension: "./src/index.tsx",
  },
  output: {
    filename: `extensions-${extName}.js`,
    path: path.resolve(__dirname, `dist/resources/extension-${extName}.js`),
    libraryTarget: "window",
    library: ["tmp", "extensions"],
  },
  resolve: {
    extensions: [".ts", ".tsx", ".js"],
  },
  externals: {
    react: "React",
    "react-dom": "ReactDOM",
    "react/jsx-runtime": "ReactJSXRuntime",
  },
  optimization: {
    minimize: true,
    minimizer: [
      new TerserWebpackPlugin({
        terserOptions: { format: { comments: false } },
        extractComments: false,
      }),
    ],
  },
  plugins: [
    new webpack.DefinePlugin({
      SYSTEM_INFO: JSON.stringify({ version: process.env.VERSION || "0.1.0" }),
    }),
  ],
  module: {
    rules: [
      {
        test: /\.(ts|js)x?$/,
        loader: "esbuild-loader",
        options: { loader: "tsx", target: "es2015" },
      },
    ],
  },
};
