import { mountProxy } from './app';
import './proxy.css';
import './mcp.css';

const root = document.getElementById('proxy-app');
if (root) mountProxy(root);
