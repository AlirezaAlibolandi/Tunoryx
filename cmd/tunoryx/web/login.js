'use strict';
const form=document.getElementById('login');
const heading=document.getElementById('auth-heading');
const description=document.getElementById('auth-description');
const submit=document.getElementById('auth-submit');
const message=document.getElementById('error');
const username=document.getElementById('username');
const password=document.getElementById('password');
const confirmation=document.getElementById('confirmation');
const code=document.getElementById('setup-code');
const retry=document.getElementById('auth-retry');
let setup=false;
async function loadAccountStatus(){
    form.hidden=true;retry.hidden=true;description.textContent='Checking account status…';
    try{
        const response=await fetch('/api/auth/status',{cache:'no-store'});
        if(!response.ok)throw new Error();
        const status=await response.json();
        if(typeof status.setupRequired!=='boolean')throw new Error();
        setup=status.setupRequired;
        heading.textContent=setup?'Create administrator account':'Welcome to Tunoryx';
        description.textContent=setup?'First-run setup · Choose your own sign-in credentials.':'Sign in to your control center.';
        username.value=setup?'admin':'';
        password.value='';confirmation.value='';code.value='';message.textContent='';
        password.autocomplete=setup?'new-password':'current-password';
        password.minLength=setup?6:1;
        username.pattern=setup?'[A-Za-z0-9_.\\-]{1,64}':'.+';
        document.getElementById('setup-fields').hidden=!setup;
        confirmation.disabled=code.disabled=!setup;
        confirmation.required=code.required=setup;
        submit.textContent=setup?'Create account and sign in':'Sign in';
        document.getElementById('login-note').hidden=setup;
        form.hidden=false;
    }catch{
        description.textContent='Unable to reach the service.';retry.hidden=false;
    }
}
retry.addEventListener('click',loadAccountStatus);
form.addEventListener('submit',async e=>{
    e.preventDefault();message.textContent='';
    if(setup&&password.value!==confirmation.value){message.textContent='Passwords do not match.';return;}
    if(setup&&([...password.value].length<6||new TextEncoder().encode(password.value).length>256)){message.textContent='Use at least 6 characters and at most 256 UTF-8 bytes.';return;}
    submit.disabled=true;
    try{
        const body={Username:username.value,Password:password.value};
        if(setup)body.Code=code.value.trim();
        const response=await fetch(setup?'/api/setup':'/api/login',{method:'POST',headers:{'Content-Type':'application/json','X-Tunoryx-Request':'1'},body:JSON.stringify(body)});
        if(response.ok){location.replace('/admin');return;}
        if(response.status===409){await loadAccountStatus();return;}
        message.textContent=response.status===429?'Too many attempts or sessions. Try again later.':setup?(response.status===401?'Invalid setup code. Read the current code on the server.':response.status===400?'Check the username and password requirements.':'Unable to save the administrator account.'):'Sign in failed. Check your credentials.';
    }catch{message.textContent='Unable to reach the service.';}finally{submit.disabled=false;}
});
loadAccountStatus();
